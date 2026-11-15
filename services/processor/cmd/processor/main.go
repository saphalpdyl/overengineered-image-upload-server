// Command processor is the asynchronous image-processing worker. It
// connects to NATS JetStream; consumers are to be added.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"connectrpc.com/grpchealth"
	"github.com/caarlos0/env/v11"
	"github.com/nats-io/nats.go"

	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
	"github.com/saphal/overengineered-image-upload-api/pkg/lifecycle"
	"github.com/saphal/overengineered-image-upload-api/pkg/logging"
)

var version = "dev"

const serviceName = "processor"

type config struct {
	Log     logging.Config
	Server  connectx.ServerConfig
	NATSURL string `env:"NATS_URL" envDefault:"nats://nats:4222"`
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
	nc, err := nats.Connect(cfg.NATSURL, nats.Name(serviceName), nats.MaxReconnects(-1))
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	defer nc.Drain()

	health := grpchealth.NewStaticChecker()
	health.SetStatus("", grpchealth.StatusServing)
	return lifecycle.Run(ctx, log,
		lifecycle.HTTPServer(log, "admin", connectx.NewAdminServer(cfg.Server.AdminAddr, health), cfg.Server.Drain),
	)
}
