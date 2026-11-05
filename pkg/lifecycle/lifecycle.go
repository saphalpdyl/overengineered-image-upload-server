// Package lifecycle runs a set of long-lived components and shuts all of them
// down when the first one fails or the process receives SIGINT/SIGTERM.
package lifecycle

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"
)

// Component blocks until ctx is cancelled or it fails.
type Component func(ctx context.Context) error

// Run blocks until all components have returned.
func Run(ctx context.Context, log *slog.Logger, components ...Component) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	g, ctx := errgroup.WithContext(ctx)
	for _, c := range components {
		g.Go(func() error { return c(ctx) })
	}
	go func() {
		<-ctx.Done()
		log.Info("shutdown initiated")
	}()
	err := g.Wait()
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// HTTPServer adapts an *http.Server into a Component with graceful drain.
func HTTPServer(log *slog.Logger, name string, srv *http.Server, drain time.Duration) Component {
	return func(ctx context.Context) error {
		ln, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			return err
		}
		log.Info("listening", "server", name, "addr", ln.Addr().String())
		errc := make(chan error, 1)
		go func() { errc <- srv.Serve(ln) }()
		select {
		case err := <-errc:
			return err
		case <-ctx.Done():
		}
		sctx, cancel := context.WithTimeout(context.Background(), drain)
		defer cancel()
		log.Info("draining", "server", name)
		if err := srv.Shutdown(sctx); err != nil {
			return err
		}
		return nil
	}
}
