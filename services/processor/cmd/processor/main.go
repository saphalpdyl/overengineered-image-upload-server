// Command processor is the asynchronous image-processing worker. It
// consumes images.created events from NATS JetStream, generates a
// thumbnail and reports the result to the catalog.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"connectrpc.com/grpchealth"
	"github.com/caarlos0/env/v11"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1/catalogv1connect"
	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
	"github.com/saphal/overengineered-image-upload-api/pkg/events"
	"github.com/saphal/overengineered-image-upload-api/pkg/lifecycle"
	"github.com/saphal/overengineered-image-upload-api/pkg/logging"
	"github.com/saphal/overengineered-image-upload-api/services/processor/internal/worker"
)

var version = "dev"

const serviceName = "processor"

type config struct {
	Log    logging.Config
	Server connectx.ServerConfig
	Worker worker.Config

	NATSURL      string `env:"NATS_URL" envDefault:"nats://nats:4222"`
	CatalogURL   string `env:"CATALOG_URL" envDefault:"http://catalog:8080"`
	BlobstoreURL string `env:"BLOBSTORE_URL" envDefault:"http://blobstore:8080"`
}

func main() {
	if err := run(context.Background()); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := env.ParseAs[config]()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	log := logging.New(cfg.Log, serviceName, version)

	nc, err := nats.Connect(cfg.NATSURL, nats.Name(serviceName), nats.MaxReconnects(-1), nats.RetryOnFailedConnect(true))
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	defer nc.Drain()
	js, err := jetstream.New(nc)
	if err != nil {
		return err
	}
	if err := events.EnsureStream(ctx, js); err != nil {
		return fmt.Errorf("jetstream stream: %w", err)
	}

	httpc := connectx.NewHTTPClient()
	catalog := catalogv1connect.NewCatalogServiceClient(httpc, cfg.CatalogURL, connectx.ClientOptions()...)
	blobs := blobstorev1connect.NewBlobStoreServiceClient(httpc, cfg.BlobstoreURL, connectx.ClientOptions()...)

	w, err := worker.New(ctx, cfg.Worker, js, catalog, blobs, log)
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	health := grpchealth.NewStaticChecker()
	health.SetStatus("", grpchealth.StatusServing)
	return lifecycle.Run(ctx, log,
		w.Run,
		lifecycle.HTTPServer(log, "admin", connectx.NewAdminServer(cfg.Server.AdminAddr, health), cfg.Server.Drain),
	)
}
