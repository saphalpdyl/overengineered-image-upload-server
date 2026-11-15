// Package server implements BlobStoreService.
//
// Blobs are content-addressed: the object key is derived from the SHA-256
// of the bytes, so uploading the same image twice stores it once.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"
	"google.golang.org/protobuf/types/known/timestamppb"

	blobstorev1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	"github.com/saphal/overengineered-image-upload-api/services/blobstore/internal/store/sqlcdb"
)

// AllowedTypes are detected from the bytes, never trusted from the client.
var AllowedTypes = []string{"image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp"}

const downloadChunk = 256 << 10

type Server struct {
	q        *sqlcdb.Queries
	s3       *minio.Client
	bucket   string
	maxBytes int64
	log      *slog.Logger
}

var _ blobstorev1connect.BlobStoreServiceHandler = (*Server)(nil)

func New(q *sqlcdb.Queries, s3 *minio.Client, bucket string, maxBytes int64, log *slog.Logger) *Server {
	return &Server{q: q, s3: s3, bucket: bucket, maxBytes: maxBytes, log: log}
}

func objectKey(hexDigest string) string {
	return fmt.Sprintf("sha256/%s/%s", hexDigest[:2], hexDigest)
}

func (s *Server) UploadBlob(ctx context.Context, stream *connect.ClientStream[blobstorev1.UploadBlobRequest]) (*connect.Response[blobstorev1.UploadBlobResponse], error) {
	// Spool to a temp file while hashing, so we know digest and size before
	// touching object storage.
	tmp, err := os.CreateTemp("", "upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	h := sha256.New()
	w := io.MultiWriter(tmp, h)
	var size int64
	for stream.Receive() {
		chunk := stream.Msg().GetChunk()
		size += int64(len(chunk))
		if size > s.maxBytes {
			return nil, connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("image larger than %d bytes", s.maxBytes))
		}
		if _, err := w.Write(chunk); err != nil {
			return nil, err
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	if size == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("empty upload"))
	}

	head := make([]byte, 512)
	n, _ := tmp.ReadAt(head, 0)
	contentType := http.DetectContentType(head[:n])
	if !slices.Contains(AllowedTypes, contentType) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unsupported content type %q", contentType))
	}

	hexDigest := hex.EncodeToString(h.Sum(nil))
	digest := "sha256:" + hexDigest

	if existing, err := s.q.GetBlob(ctx, digest); err == nil {
		return uploadResponse(existing, true), nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	key := objectKey(hexDigest)
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := s.s3.PutObject(ctx, s.bucket, key, tmp, size, minio.PutObjectOptions{ContentType: contentType}); err != nil {
		return nil, fmt.Errorf("put object: %w", err)
	}

	row, err := s.q.InsertBlob(ctx, sqlcdb.InsertBlobParams{
		Digest: digest, SizeBytes: size, ContentType: contentType, ObjectKey: key,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// An identical upload finished first; same bytes, same key.
		existing, err := s.q.GetBlob(ctx, digest)
		if err != nil {
			return nil, err
		}
		return uploadResponse(existing, true), nil
	}
	if err != nil {
		return nil, err
	}
	s.log.InfoContext(ctx, "blob stored", "digest", digest, "size", size, "content_type", contentType)
	return uploadResponse(row, false), nil
}

func (s *Server) GetBlob(ctx context.Context, req *connect.Request[blobstorev1.GetBlobRequest]) (*connect.Response[blobstorev1.GetBlobResponse], error) {
	row, err := s.q.GetBlob(ctx, req.Msg.GetDigest())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&blobstorev1.GetBlobResponse{Blob: toProto(row)}), nil
}

func (s *Server) DownloadBlob(ctx context.Context, req *connect.Request[blobstorev1.DownloadBlobRequest], stream *connect.ServerStream[blobstorev1.DownloadBlobResponse]) error {
	row, err := s.q.GetBlob(ctx, req.Msg.GetDigest())
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewError(connect.CodeNotFound, errors.New("blob not found"))
	}
	if err != nil {
		return err
	}
	obj, err := s.s3.GetObject(ctx, s.bucket, row.ObjectKey, minio.GetObjectOptions{})
	if err != nil {
		return err
	}
	defer obj.Close()

	if err := stream.Send(&blobstorev1.DownloadBlobResponse{Blob: toProto(row)}); err != nil {
		return err
	}
	buf := make([]byte, downloadChunk)
	for {
		n, err := obj.Read(buf)
		if n > 0 {
			if serr := stream.Send(&blobstorev1.DownloadBlobResponse{Chunk: buf[:n]}); serr != nil {
				return serr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read object: %w", err)
		}
	}
}

func uploadResponse(b sqlcdb.Blob, dedup bool) *connect.Response[blobstorev1.UploadBlobResponse] {
	return connect.NewResponse(&blobstorev1.UploadBlobResponse{Blob: toProto(b), Deduplicated: dedup})
}

func toProto(b sqlcdb.Blob) *blobstorev1.Blob {
	return &blobstorev1.Blob{
		Digest:      b.Digest,
		SizeBytes:   b.SizeBytes,
		ContentType: b.ContentType,
		CreateTime:  timestamppb.New(b.CreatedAt),
	}
}
