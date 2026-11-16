// Command blobstore runs the blobstore service.
//
//	blobstore serve              ConnectRPC server (default)
//	blobstore migrate [up|down|status]
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"connectrpc.com/connect"
	"github.com/caarlos0/env/v11"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/saphal/overengineered-image-upload-api/gen/go/imageapi/blobstore/v1/blobstorev1connect"
	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
	"github.com/saphal/overengineered-image-upload-api/pkg/dbx"
	"github.com/saphal/overengineered-image-upload-api/pkg/lifecycle"
	"github.com/saphal/overengineered-image-upload-api/pkg/logging"
	"github.com/saphal/overengineered-image-upload-api/services/blobstore/internal/server"
	"github.com/saphal/overengineered-image-upload-api/services/blobstore/internal/store"
	"github.com/saphal/overengineered-image-upload-api/services/blobstore/internal/store/sqlcdb"
)

var version = "dev"

const serviceName = "blobstore"

type config struct {
	Log      logging.Config
	Server   connectx.ServerConfig
	Database dbx.Config

	S3Endpoint  string `env:"S3_ENDPOINT" envDefault:"minio:9000"`
	S3AccessKey string `env:"S3_ACCESS_KEY,unset"`
	S3SecretKey string `env:"S3_SECRET_KEY,unset"`
	S3Bucket    string `env:"S3_BUCKET" envDefault:"images"`
	S3UseTLS    bool   `env:"S3_USE_TLS" envDefault:"false"`
	MaxBytes    int64  `env:"MAX_UPLOAD_BYTES" envDefault:"33554432"` // 32 MiB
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

	srv, err := connectx.NewServer(cfg.Server, log, blobstorev1connect.BlobStoreServiceName)
	if err != nil {
		return err
	}
	if cfg.S3AccessKey == "" || cfg.S3SecretKey == "" {
		return errors.New("config: S3_ACCESS_KEY and S3_SECRET_KEY are required to serve")
	}
	s3, err := minio.New(cfg.S3Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.S3AccessKey, cfg.S3SecretKey, ""),
		Secure: cfg.S3UseTLS,
	})
	if err != nil {
		return err
	}
	if err := ensureBucket(ctx, s3, cfg.S3Bucket); err != nil {
		return fmt.Errorf("bucket: %w", err)
	}
	handler := server.New(sqlcdb.New(pool), s3, cfg.S3Bucket, cfg.MaxBytes, log)
	srv.Handle(blobstorev1connect.NewBlobStoreServiceHandler(handler, srv.HandlerOptions(connect.WithReadMaxBytes(2<<20))...))

	if _, err := sqlcdb.New(pool).Ping(ctx); err != nil {
		return fmt.Errorf("database not reachable: %w", err)
	}
	srv.MarkReady()
	return lifecycle.Run(ctx, log, srv.Components()...)
}

func ensureBucket(ctx context.Context, s3 *minio.Client, bucket string) error {
	ok, err := s3.BucketExists(ctx, bucket)
	if err != nil || ok {
		return err
	}
	return s3.MakeBucket(ctx, bucket, minio.MakeBucketOptions{})
}
