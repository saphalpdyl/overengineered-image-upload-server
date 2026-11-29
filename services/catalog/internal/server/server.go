// Package server implements CatalogService.
package server

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	blobstorev1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	catalogv1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1/catalogv1connect"
	eventsv1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/events/v1"
	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
	"github.com/saphal/overengineered-image-upload-api/pkg/events"
	"github.com/saphal/overengineered-image-upload-api/services/catalog/internal/store/sqlcdb"
	"github.com/saphal/overengineered-image-upload-api/services/catalog/internal/tags"
)

const defaultLimit = 20

// wallClock is the format of EXIF times on the wire: a local date and time
// without a zone (see ExifMetadata.taken_at).
const wallClock = "2006-01-02T15:04:05"

type Server struct {
	pool  *pgxpool.Pool
	q     *sqlcdb.Queries
	blobs blobstorev1connect.BlobStoreServiceClient
	js    jetstream.JetStream
	log   *slog.Logger
}

var _ catalogv1connect.CatalogServiceHandler = (*Server)(nil)

func New(pool *pgxpool.Pool, blobs blobstorev1connect.BlobStoreServiceClient, js jetstream.JetStream, log *slog.Logger) *Server {
	return &Server{pool: pool, q: sqlcdb.New(pool), blobs: blobs, js: js, log: log}
}

func (s *Server) CreateImage(ctx context.Context, req *connect.Request[catalogv1.CreateImageRequest]) (*connect.Response[catalogv1.CreateImageResponse], error) {
	m := req.Msg
	if v := tags.Validate(m.GetTags()); len(v) > 0 {
		return nil, connectx.InvalidArgument("invalid tags", v...)
	}

	blobRes, err := s.blobs.GetBlob(ctx, connect.NewRequest(&blobstorev1.GetBlobRequest{Digest: m.GetBlobDigest()}))
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("blob does not exist; upload it first"))
	}
	if err != nil {
		return nil, err
	}
	blob := blobRes.Msg.GetBlob()

	var row sqlcdb.Image
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		row, err = q.InsertImage(ctx, sqlcdb.InsertImageParams{
			ID:               uuid.Must(uuid.NewV7()),
			BlobDigest:       blob.GetDigest(),
			SizeBytes:        blob.GetSizeBytes(),
			ContentType:      blob.GetContentType(),
			OriginalFilename: m.GetOriginalFilename(),
		})
		if err != nil {
			return err
		}
		return upsertTags(ctx, q, row.ID, m.GetTags())
	})
	if err != nil {
		return nil, err
	}

	// Published after commit. If NATS is down the record stays "pending";
	// an outbox would close that gap, but we keep it simple.
	s.publishCreated(ctx, row)

	return connect.NewResponse(&catalogv1.CreateImageResponse{Image: toProto(row, m.GetTags())}), nil
}

func (s *Server) publishCreated(ctx context.Context, row sqlcdb.Image) {
	data, err := proto.Marshal(&eventsv1.ImageCreated{
		ImageId: row.ID.String(), BlobDigest: row.BlobDigest, ContentType: row.ContentType,
	})
	if err == nil {
		// Msg ID = image ID: JetStream drops duplicates within its window.
		_, err = s.js.Publish(ctx, events.SubjectImageCreated, data, jetstream.WithMsgID(row.ID.String()))
	}
	if err != nil {
		s.log.ErrorContext(ctx, "publish images.created failed", "image_id", row.ID, "error", err)
	}
}

func (s *Server) GetImage(ctx context.Context, req *connect.Request[catalogv1.GetImageRequest]) (*connect.Response[catalogv1.GetImageResponse], error) {
	id := uuid.MustParse(req.Msg.GetId()) // format checked by protovalidate
	row, err := s.q.GetImage(ctx, id)
	if err != nil {
		return nil, notFound(err)
	}
	t, err := loadTags(ctx, s.q, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&catalogv1.GetImageResponse{Image: toProto(row, t)}), nil
}

func (s *Server) ListImages(ctx context.Context, req *connect.Request[catalogv1.ListImagesRequest]) (*connect.Response[catalogv1.ListImagesResponse], error) {
	m := req.Msg
	params := sqlcdb.ListImagesParams{Lim: m.GetLimit(), Off: m.GetOffset(), TagKeys: []string{}, TagValues: []string{}}
	if params.Lim == 0 {
		params.Lim = defaultLimit
	}
	if d := m.GetBlobDigest(); d != "" {
		params.BlobDigest = &d
	}
	var err error
	if params.TakenFrom, err = parseWallClock("taken_from", m.TakenFrom); err != nil {
		return nil, err
	}
	if params.TakenBefore, err = parseWallClock("taken_before", m.TakenBefore); err != nil {
		return nil, err
	}
	params.HasLocation = m.HasLocation
	if b := m.GetBbox(); b != nil {
		minLat, maxLat, minLon, maxLon := b.GetMinLatitude(), b.GetMaxLatitude(), b.GetMinLongitude(), b.GetMaxLongitude()
		params.MinLat, params.MaxLat, params.MinLon, params.MaxLon = &minLat, &maxLat, &minLon, &maxLon
	}
	seen := map[[2]string]bool{}
	for _, f := range m.GetTagFilters() {
		pair := [2]string{f.GetKey(), f.GetValue()}
		if !seen[pair] { // duplicates would break the count-based match
			seen[pair] = true
			params.TagKeys = append(params.TagKeys, f.GetKey())
			params.TagValues = append(params.TagValues, f.GetValue())
		}
	}

	rows, err := s.q.ListImages(ctx, params)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	tagRows, err := s.q.ListTagsForImages(ctx, ids)
	if err != nil {
		return nil, err
	}
	byImage := map[uuid.UUID]map[string]string{}
	for _, t := range tagRows {
		if byImage[t.ImageID] == nil {
			byImage[t.ImageID] = map[string]string{}
		}
		byImage[t.ImageID][t.Key] = t.Value
	}
	out := &catalogv1.ListImagesResponse{Images: make([]*catalogv1.Image, len(rows))}
	for i, r := range rows {
		out.Images[i] = toProto(r, byImage[r.ID])
	}
	return connect.NewResponse(out), nil
}

func (s *Server) UpdateImageTags(ctx context.Context, req *connect.Request[catalogv1.UpdateImageTagsRequest]) (*connect.Response[catalogv1.UpdateImageTagsResponse], error) {
	m := req.Msg
	id := uuid.MustParse(m.GetId())

	var (
		row  sqlcdb.Image
		next map[string]string
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Row lock serialises concurrent tag updates on the same record, so
		// the MaxTags check below cannot be raced.
		if _, err := q.GetImageForUpdate(ctx, id); err != nil {
			return notFound(err)
		}
		current, err := loadTags(ctx, q, id)
		if err != nil {
			return err
		}
		var violations []connectx.FieldViolation
		next, violations = tags.Apply(current, m.GetUpsert(), m.GetRemove())
		if len(violations) > 0 {
			return connectx.InvalidArgument("invalid tags", violations...)
		}
		if len(m.GetRemove()) > 0 {
			if err := q.DeleteTags(ctx, id, m.GetRemove()); err != nil {
				return err
			}
		}
		if err := upsertTags(ctx, q, id, m.GetUpsert()); err != nil {
			return err
		}
		row, err = q.TouchImage(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&catalogv1.UpdateImageTagsResponse{Image: toProto(row, next)}), nil
}

// DeleteImage removes one record. The blob is not touched: other records may
// still reference it, and orphaned blobs are left for a deferred cleanup.
// If the processor is still working on this image, its CompleteProcessing
// call will get NotFound, which it treats as "nothing to do".
func (s *Server) DeleteImage(ctx context.Context, req *connect.Request[catalogv1.DeleteImageRequest]) (*connect.Response[catalogv1.DeleteImageResponse], error) {
	n, err := s.q.DeleteImage(ctx, uuid.MustParse(req.Msg.GetId()))
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("image not found"))
	}
	return connect.NewResponse(&catalogv1.DeleteImageResponse{}), nil
}

func (s *Server) CompleteProcessing(ctx context.Context, req *connect.Request[catalogv1.CompleteProcessingRequest]) (*connect.Response[catalogv1.CompleteProcessingResponse], error) {
	m := req.Msg
	p := sqlcdb.CompleteProcessingParams{ID: uuid.MustParse(m.GetId())}
	if m.GetSuccess() {
		w, h, d := m.GetWidth(), m.GetHeight(), m.GetThumbnailDigest()
		p.Status, p.Width, p.Height, p.ThumbnailDigest = sqlcdb.ProcessingStatusReady, &w, &h, &d
	} else {
		e := m.GetError()
		p.Status, p.ProcessingError = sqlcdb.ProcessingStatusFailed, &e
	}
	// Fields the file does not have stay NULL; a reprocessed image
	// overwrites whatever an earlier attempt stored.
	if x := m.GetExif(); x != nil {
		var err error
		if p.TakenAt, err = parseWallClock("exif.taken_at", x.TakenAt); err != nil {
			return nil, err
		}
		if p.TakenAt != nil {
			p.TakenAtUtcOffsetMinutes = x.TakenAtUtcOffsetMinutes
		}
		if x.Latitude != nil && x.Longitude != nil {
			p.Latitude, p.Longitude = x.Latitude, x.Longitude
		}
	}
	if _, err := s.q.CompleteProcessing(ctx, p); err != nil {
		return nil, notFound(err)
	}
	return connect.NewResponse(&catalogv1.CompleteProcessingResponse{}), nil
}

func upsertTags(ctx context.Context, q *sqlcdb.Queries, id uuid.UUID, t map[string]string) error {
	if len(t) == 0 {
		return nil
	}
	keys := slices.Sorted(maps.Keys(t))
	vals := make([]string, len(keys))
	for i, k := range keys {
		vals[i] = t[k]
	}
	return q.UpsertTags(ctx, id, keys, vals)
}

func loadTags(ctx context.Context, q *sqlcdb.Queries, id uuid.UUID) (map[string]string, error) {
	rows, err := q.ListTagsForImage(ctx, id)
	if err != nil {
		return nil, err
	}
	t := make(map[string]string, len(rows))
	for _, r := range rows {
		t[r.Key] = r.Value
	}
	return t, nil
}

// parseWallClock turns an optional "YYYY-MM-DDTHH:MM:SS" into a zone-less
// time (time.UTC is only the container). protovalidate has checked the
// shape; this also rejects impossible dates such as February 30th.
func parseWallClock(field string, v *string) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	t, err := time.Parse(wallClock, *v)
	if err != nil {
		return nil, connectx.InvalidArgument("invalid date-time", connectx.FieldViolation{
			Field: field, Description: "must be a valid date-time like 2024-05-01T14:30:00",
		})
	}
	return &t, nil
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewError(connect.CodeNotFound, errors.New("image not found"))
	}
	return err
}

var statusToProto = map[sqlcdb.ProcessingStatus]catalogv1.ProcessingStatus{
	sqlcdb.ProcessingStatusPending: catalogv1.ProcessingStatus_PROCESSING_STATUS_PENDING,
	sqlcdb.ProcessingStatusReady:   catalogv1.ProcessingStatus_PROCESSING_STATUS_READY,
	sqlcdb.ProcessingStatusFailed:  catalogv1.ProcessingStatus_PROCESSING_STATUS_FAILED,
}

func toProto(r sqlcdb.Image, t map[string]string) *catalogv1.Image {
	img := &catalogv1.Image{
		Id:               r.ID.String(),
		BlobDigest:       r.BlobDigest,
		SizeBytes:        r.SizeBytes,
		ContentType:      r.ContentType,
		OriginalFilename: r.OriginalFilename,
		Tags:             t,
		Status:           statusToProto[r.Status],
		CreateTime:       timestamppb.New(r.CreatedAt),
		UpdateTime:       timestamppb.New(r.UpdatedAt),
	}
	if r.Width != nil {
		img.Width = *r.Width
	}
	if r.Height != nil {
		img.Height = *r.Height
	}
	if r.ThumbnailDigest != nil {
		img.ThumbnailDigest = *r.ThumbnailDigest
	}
	if r.ProcessingError != nil {
		img.ProcessingError = *r.ProcessingError
	}
	if r.TakenAt != nil || r.Latitude != nil {
		x := &catalogv1.ExifMetadata{
			TakenAtUtcOffsetMinutes: r.TakenAtUtcOffsetMinutes,
			Latitude:                r.Latitude,
			Longitude:               r.Longitude,
		}
		if r.TakenAt != nil {
			x.TakenAt = proto.String(r.TakenAt.Format(wallClock))
		}
		img.Exif = x
	}
	return img
}
