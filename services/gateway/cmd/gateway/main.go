// Command gateway is the public HTTP edge. It will translate REST calls into
// ConnectRPC calls to the internal services.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"connectrpc.com/grpchealth"
	"github.com/caarlos0/env/v11"

	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
	"github.com/saphal/overengineered-image-upload-api/pkg/lifecycle"
	"github.com/saphal/overengineered-image-upload-api/pkg/logging"
)

var version = "dev"

const serviceName = "gateway"

type config struct {
	Log          logging.Config
	Server       connectx.ServerConfig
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
	mux := http.NewServeMux() // routes go here

	health := grpchealth.NewStaticChecker()
	health.SetStatus("", grpchealth.StatusServing)

	api := connectx.NewH2CServer(cfg.Server.Addr, mux)
	return lifecycle.Run(ctx, log,
		lifecycle.HTTPServer(log, "api", api, cfg.Server.Drain),
		lifecycle.HTTPServer(log, "admin", connectx.NewAdminServer(cfg.Server.AdminAddr, health), cfg.Server.Drain),
	)
}
