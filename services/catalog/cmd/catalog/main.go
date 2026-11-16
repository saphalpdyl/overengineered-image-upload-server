// Command catalog runs the catalog service.
//
//	catalog serve              ConnectRPC server (default)
//	catalog migrate [up|down|status]
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/caarlos0/env/v11"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/catalog/v1/catalogv1connect"
	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
	"github.com/saphal/overengineered-image-upload-api/pkg/dbx"
	"github.com/saphal/overengineered-image-upload-api/pkg/events"
	"github.com/saphal/overengineered-image-upload-api/pkg/lifecycle"
	"github.com/saphal/overengineered-image-upload-api/pkg/logging"
	"github.com/saphal/overengineered-image-upload-api/services/catalog/internal/server"
	"github.com/saphal/overengineered-image-upload-api/services/catalog/internal/store"
	"github.com/saphal/overengineered-image-upload-api/services/catalog/internal/store/sqlcdb"
)

var version = "dev"

const serviceName = "catalog"

type config struct {
	Log      logging.Config
	Server   connectx.ServerConfig
	Database dbx.Config

	BlobstoreURL string `env:"BLOBSTORE_URL" envDefault:"http://blobstore:8080"`
	NATSURL      string `env:"NATS_URL" envDefault:"nats://nats:4222"`
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	cfg, err := env.ParseAs[config]()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	log := logging.New(cfg.Log, serviceName, version)

	pool, err := dbx.Open(ctx, cfg.Database)
	if err != nil {
		return err
	}
	defer pool.Close()

	switch cmd {
	case "migrate":
		action := ""
		if len(args) > 0 {
			action = args[0]
		}
		return dbx.Migrate(ctx, log, pool, store.Migrations, "migrations", action)
	case "serve":
	default:
		return fmt.Errorf("unknown command %q (want serve|migrate)", cmd)
	}

	srv, err := connectx.NewServer(cfg.Server, log, catalogv1connect.CatalogServiceName)
	if err != nil {
		return err
	}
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

	blobs := blobstorev1connect.NewBlobStoreServiceClient(connectx.NewHTTPClient(), cfg.BlobstoreURL, connectx.ClientOptions()...)
	srv.Handle(catalogv1connect.NewCatalogServiceHandler(server.New(pool, blobs, js, log), srv.HandlerOptions()...))

	if _, err := sqlcdb.New(pool).Ping(ctx); err != nil {
		return fmt.Errorf("database not reachable: %w", err)
	}
	srv.MarkReady()
	return lifecycle.Run(ctx, log, srv.Components()...)
}
