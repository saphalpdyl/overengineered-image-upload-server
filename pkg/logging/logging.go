// Package logging builds the process-wide slog logger.
//
// Logs go to stdout (fd 1), where the Docker logging driver picks them up;
// view them with `docker compose logs` or Dozzle (http://localhost:8888).
// JSON is the default because Dozzle renders JSON log lines as fields.
package logging

import (
	"log/slog"
	"os"
	"strings"
)

// Config is embedded into every service config.
type Config struct {
	Level  string `env:"LOG_LEVEL" envDefault:"info"`  // debug | info | warn | error
	Format string `env:"LOG_FORMAT" envDefault:"json"` // json | text
}

// New builds the logger and installs it as slog's default.
func New(cfg Config, service, version string) *slog.Logger {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(cfg.Level)); err != nil {
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl, AddSource: lvl <= slog.LevelDebug}
	var h slog.Handler
	if strings.EqualFold(cfg.Format, "text") {
		h = slog.NewTextHandler(os.Stdout, opts)
	} else {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	l := slog.New(h).With("service", service, "version", version)
	slog.SetDefault(l)
	return l
}
