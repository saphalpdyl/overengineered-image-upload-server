// Command gateway is the public HTTP edge. It translates REST calls into
// ConnectRPC calls to the internal services.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"connectrpc.com/grpchealth"
	"github.com/caarlos0/env/v11"

	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1/catalogv1connect"
	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
	"github.com/saphal/overengineered-image-upload-api/pkg/lifecycle"
	"github.com/saphal/overengineered-image-upload-api/pkg/logging"
	"github.com/saphal/overengineered-image-upload-api/services/gateway/internal/api"
)

var version = "dev"

const serviceName = "gateway"

type config struct {
	Log            logging.Config
	Server         connectx.ServerConfig
	CatalogURL     string `env:"CATALOG_URL" envDefault:"http://catalog:8080"`
	BlobstoreURL   string `env:"BLOBSTORE_URL" envDefault:"http://blobstore:8080"`
	MaxUploadBytes int64  `env:"MAX_UPLOAD_BYTES" envDefault:"33554432"` // 32 MiB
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

	httpc := connectx.NewHTTPClient()
	catalog := catalogv1connect.NewCatalogServiceClient(httpc, cfg.CatalogURL, connectx.ClientOptions()...)
	blobs := blobstorev1connect.NewBlobStoreServiceClient(httpc, cfg.BlobstoreURL, connectx.ClientOptions()...)
	handler := api.New(catalog, blobs, log, cfg.MaxUploadBytes).Handler()

	health := grpchealth.NewStaticChecker()
	health.SetStatus("", grpchealth.StatusServing)
	return lifecycle.Run(ctx, log,
		lifecycle.HTTPServer(log, "api", connectx.NewH2CServer(cfg.Server.Addr, handler), cfg.Server.Drain),
		lifecycle.HTTPServer(log, "admin", connectx.NewAdminServer(cfg.Server.AdminAddr, health), cfg.Server.Drain),
	)
}
