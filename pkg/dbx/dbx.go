// Package dbx provides the shared Postgres pool and goose migration runner.
package dbx

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

type Config struct {
	URL      string `env:"DATABASE_URL,required,unset"`
	MaxConns int32  `env:"DATABASE_MAX_CONNS" envDefault:"10"`
}

func Open(ctx context.Context, cfg Config) (*pgxpool.Pool, error) {
	pc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("database url: %w", err)
	}
	pc.MaxConns = cfg.MaxConns
	return pgxpool.NewWithConfig(ctx, pc)
}

// Migrate runs goose against migrations embedded under dir in fsys.
// action: up | down | status.
func Migrate(ctx context.Context, log *slog.Logger, pool *pgxpool.Pool, fsys fs.FS, dir, action string) error {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		return err
	}
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, db, sub)
	if err != nil {
		return err
	}
	switch action {
	case "", "up":
		res, err := p.Up(ctx)
		for _, r := range res {
			log.Info("migration applied", "migration", r.Source.Version, "path", r.Source.Path)
		}
		return err
	case "down":
		_, err := p.Down(ctx)
		return err
	case "status":
		st, err := p.Status(ctx)
		for _, s := range st {
			log.Info("migration", "migration", s.Source.Version, "state", s.State, "path", s.Source.Path)
		}
		return err
	}
	return fmt.Errorf("unknown migrate action %q", action)
}
