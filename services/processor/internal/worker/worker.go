// Package worker consumes images.created events from JetStream and
// processes each image.
package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"github.com/nats-io/nats.go/jetstream"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"

	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	catalogv1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1/catalogv1connect"
	eventsv1 "github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/events/v1"
	"github.com/saphal/overengineered-image-upload-api/pkg/blobclient"
	"github.com/saphal/overengineered-image-upload-api/pkg/events"
	"github.com/saphal/overengineered-image-upload-api/services/processor/internal/imaging"
)

const (
	ConsumerName = "processor"
	maxDeliver   = 5
	ackWait      = 2 * time.Minute
	jobTimeout   = 90 * time.Second // must stay below ackWait
)

type Config struct {
	Workers      int `env:"WORKERS" envDefault:"4"`
	ThumbnailMax int `env:"THUMBNAIL_MAX_DIM" envDefault:"320"`
}

type Worker struct {
	cfg     Config
	cons    jetstream.Consumer
	catalog catalogv1connect.CatalogServiceClient
	blobs   blobstorev1connect.BlobStoreServiceClient
	log     *slog.Logger
}

// New creates (or updates) the durable consumer. Durable means progress
// survives restarts, and several processor replicas share the work.
func New(ctx context.Context, cfg Config, js jetstream.JetStream, catalog catalogv1connect.CatalogServiceClient, blobs blobstorev1connect.BlobStoreServiceClient, log *slog.Logger) (*Worker, error) {
	cons, err := js.CreateOrUpdateConsumer(ctx, events.StreamName, jetstream.ConsumerConfig{
		Durable:       ConsumerName,
		FilterSubject: events.SubjectImageCreated,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       ackWait,
		MaxDeliver:    maxDeliver,
		MaxAckPending: cfg.Workers * 4,
	})
	if err != nil {
		return nil, err
	}
	return &Worker{cfg: cfg, cons: cons, catalog: catalog, blobs: blobs, log: log}, nil
}

// Run processes messages with cfg.Workers goroutines until ctx ends.
func (w *Worker) Run(ctx context.Context) error {
	it, err := w.cons.Messages()
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); it.Stop() }()

	g, ctx := errgroup.WithContext(ctx)
	for range w.cfg.Workers {
		g.Go(func() error {
			for {
				msg, err := it.Next()
				if errors.Is(err, jetstream.ErrMsgIteratorClosed) {
					return nil
				}
				if err != nil {
					return err
				}
				w.handle(ctx, msg)
			}
		})
	}
	w.log.Info("processing images", "workers", w.cfg.Workers)
	return g.Wait()
}

func (w *Worker) handle(ctx context.Context, msg jetstream.Msg) {
	var ev eventsv1.ImageCreated
	if err := proto.Unmarshal(msg.Data(), &ev); err != nil {
		w.log.Error("dropping malformed event", "error", err)
		_ = msg.Term()
		return
	}
	log := w.log.With("image_id", ev.GetImageId(), "blob_digest", ev.GetBlobDigest())
	attempt := 1
	if md, err := msg.Metadata(); err == nil {
		attempt = int(md.NumDelivered)
	}

	jctx, cancel := context.WithTimeout(ctx, jobTimeout)
	defer cancel()
	start := time.Now()
	result, err := w.process(jctx, &ev)

	switch {
	case err == nil:
		err = w.complete(jctx, &catalogv1.CompleteProcessingRequest{
			Id: ev.GetImageId(), Success: true,
			Width: int32(result.Width), Height: int32(result.Height), ThumbnailDigest: result.thumbDigest,
			Exif: result.exif,
		})
		if err == nil {
			log.Info("image processed", "width", result.Width, "height", result.Height,
				"has_taken_at", result.exif.TakenAt != nil, "has_location", result.exif.Latitude != nil,
				"duration", time.Since(start))
			_ = msg.Ack()
			return
		}
	case errors.Is(err, imaging.ErrInvalidImage):
		log.Warn("image cannot be processed", "error", err)
		req := failed(&ev, err)
		req.Exif = result.exif // EXIF may be readable even if the pixels are not
		if err = w.complete(jctx, req); err == nil {
			_ = msg.Ack()
			return
		}
	}

	// Transient failure (network, dependency down): retry with backoff.
	if attempt >= maxDeliver {
		log.Error("giving up after max attempts", "attempts", attempt, "error", err)
		_ = w.complete(context.WithoutCancel(ctx), failed(&ev, fmt.Errorf("gave up after %d attempts: %w", attempt, err)))
		_ = msg.Term()
		return
	}
	delay := time.Duration(attempt*attempt) * time.Second
	log.Warn("processing failed; will retry", "attempt", attempt, "retry_in", delay, "error", err)
	_ = msg.NakWithDelay(delay)
}

type result struct {
	imaging.Result
	thumbDigest string
	exif        *catalogv1.ExifMetadata
}

func (w *Worker) process(ctx context.Context, ev *eventsv1.ImageCreated) (result, error) {
	_, rc, err := blobclient.Download(ctx, w.blobs, ev.GetBlobDigest())
	if err != nil {
		return result{}, fmt.Errorf("download: %w", err)
	}
	data, err := io.ReadAll(rc)
	rc.Close()
	if err != nil {
		return result{}, fmt.Errorf("download: %w", err)
	}

	exif := exifProto(imaging.ExtractMetadata(data))
	res, err := imaging.Thumbnail(data, w.cfg.ThumbnailMax)
	if err != nil {
		return result{exif: exif}, err
	}

	// Thumbnails are just blobs too, so identical images share one.
	up, err := blobclient.Upload(ctx, w.blobs, "thumbnail", bytes.NewReader(res.Thumbnail))
	if err != nil {
		return result{}, fmt.Errorf("upload thumbnail: %w", err)
	}
	return result{Result: res, thumbDigest: up.GetBlob().GetDigest(), exif: exif}, nil
}

// exifProto converts extracted metadata to the wire form. Missing values
// stay unset, which the catalog stores as NULL.
func exifProto(md imaging.Metadata) *catalogv1.ExifMetadata {
	x := &catalogv1.ExifMetadata{Latitude: md.Latitude, Longitude: md.Longitude}
	if md.TakenAt != nil {
		x.TakenAt = proto.String(md.TakenAt.Format("2006-01-02T15:04:05"))
		if md.UTCOffsetMinutes != nil {
			x.TakenAtUtcOffsetMinutes = proto.Int32(int32(*md.UTCOffsetMinutes))
		}
	}
	return x
}

func (w *Worker) complete(ctx context.Context, req *catalogv1.CompleteProcessingRequest) error {
	_, err := w.catalog.CompleteProcessing(ctx, connect.NewRequest(req))
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil // record no longer exists; nothing to update
	}
	return err
}

func failed(ev *eventsv1.ImageCreated, err error) *catalogv1.CompleteProcessingRequest {
	return &catalogv1.CompleteProcessingRequest{Id: ev.GetImageId(), Success: false, Error: err.Error()}
}
