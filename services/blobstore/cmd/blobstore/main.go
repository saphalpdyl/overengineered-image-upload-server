// Command blobstore runs the blobstore service.
//
//	blobstore serve              ConnectRPC server (default)
//	blobstore migrate [up|down|status]
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/caarlos0/env/v11"

	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
	"github.com/saphal/overengineered-image-upload-api/pkg/dbx"
	"github.com/saphal/overengineered-image-upload-api/pkg/lifecycle"
	"github.com/saphal/overengineered-image-upload-api/pkg/observability"
	"github.com/saphal/overengineered-image-upload-api/services/blobstore/internal/store"
	"github.com/saphal/overengineered-image-upload-api/services/blobstore/internal/store/sqlcdb"
)

var version = "dev"

const serviceName = "blobstore"

type config struct {
	Observability observability.Config
	Server        connectx.ServerConfig
	Database      dbx.Config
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
	log := observability.NewLogger(cfg.Observability, serviceName, version)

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

	tel, err := observability.Setup(ctx, cfg.Observability, serviceName, version)
	if err != nil {
		return err
	}
	defer tel.Shutdown(context.Background())

	srv, err := connectx.NewServer(cfg.Server, log, tel, blobstorev1connect.BlobStoreServiceName)
	if err != nil {
		return err
	}
	srv.Handle(blobstorev1connect.NewBlobStoreServiceHandler(blobstorev1connect.UnimplementedBlobStoreServiceHandler{}, srv.HandlerOptions()...))

	if _, err := sqlcdb.New(pool).Ping(ctx); err != nil {
		return fmt.Errorf("database not reachable: %w", err)
	}
	srv.MarkReady()
	return lifecycle.Run(ctx, log, srv.Components()...)
}
