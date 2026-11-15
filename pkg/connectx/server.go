// Package connectx is the shared ConnectRPC platform layer: every service
// gets the same interceptor chain, health checking, reflection, admin
// (health) endpoints and h2c transport.
package connectx

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"
	"connectrpc.com/grpcreflect"
	"connectrpc.com/validate"

	"github.com/saphal/overengineered-image-upload-api/pkg/lifecycle"
)

// ServerConfig is embedded into service configs.
type ServerConfig struct {
	Addr      string        `env:"RPC_ADDR" envDefault:":8080"`
	AdminAddr string        `env:"ADMIN_ADDR" envDefault:":9090"`
	Drain     time.Duration `env:"SHUTDOWN_DRAIN" envDefault:"15s"`
}

// Server bundles the RPC mux and the admin (health) mux.
type Server struct {
	cfg    ServerConfig
	log    *slog.Logger
	mux    *http.ServeMux
	Health *grpchealth.StaticChecker
	names  []string
	opts   []connect.HandlerOption
}

// NewServer creates a server. Health starts NOT_SERVING for every service
// until MarkReady is called, so nothing routes traffic to it too early.
func NewServer(cfg ServerConfig, log *slog.Logger, serviceNames ...string) (*Server, error) {
	health := grpchealth.NewStaticChecker()
	for _, n := range append([]string{""}, serviceNames...) {
		health.SetStatus(n, grpchealth.StatusNotServing)
	}
	s := &Server{
		cfg:    cfg,
		log:    log,
		mux:    http.NewServeMux(),
		Health: health,
		names:  serviceNames,
		opts: []connect.HandlerOption{
			connect.WithInterceptors(
				newRequestIDInterceptor(),
				newLoggingInterceptor(log),
				validate.NewInterceptor(),
			),
			connect.WithRecover(func(ctx context.Context, spec connect.Spec, _ http.Header, r any) error {
				log.ErrorContext(ctx, "panic in handler", "procedure", spec.Procedure, "panic", r)
				return connect.NewError(connect.CodeInternal, nil)
			}),
		},
	}
	s.mux.Handle(grpchealth.NewHandler(health))
	reflector := grpcreflect.NewStaticReflector(serviceNames...)
	s.mux.Handle(grpcreflect.NewHandlerV1(reflector))
	s.mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
	return s, nil
}

// HandlerOptions returns the shared handler options (interceptors etc).
func (s *Server) HandlerOptions(extra ...connect.HandlerOption) []connect.HandlerOption {
	return append(append([]connect.HandlerOption{}, s.opts...), extra...)
}

// Handle mounts a generated Connect handler.
func (s *Server) Handle(path string, h http.Handler) { s.mux.Handle(path, h) }

// MarkReady flips every registered service to SERVING.
func (s *Server) MarkReady() {
	for _, n := range append([]string{""}, s.names...) {
		s.Health.SetStatus(n, grpchealth.StatusServing)
	}
}

// MarkNotReady is used during shutdown so load balancers drain us first.
func (s *Server) MarkNotReady() {
	for _, n := range append([]string{""}, s.names...) {
		s.Health.SetStatus(n, grpchealth.StatusNotServing)
	}
}

// Components returns lifecycle components for the RPC and admin servers.
func (s *Server) Components() []lifecycle.Component {
	return []lifecycle.Component{
		lifecycle.HTTPServer(s.log, "rpc", NewH2CServer(s.cfg.Addr, s.mux), s.cfg.Drain),
		lifecycle.HTTPServer(s.log, "admin", NewAdminServer(s.cfg.AdminAddr, s.Health), s.cfg.Drain),
		func(ctx context.Context) error { <-ctx.Done(); s.MarkNotReady(); return nil },
	}
}

// NewH2CServer returns an http.Server speaking HTTP/1.1 and cleartext
// HTTP/2 (required for gRPC and bidi/client streaming without TLS).
func NewH2CServer(addr string, h http.Handler) *http.Server {
	var p http.Protocols
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		Protocols:         &p,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
}

// NewAdminServer exposes /healthz (liveness) and /readyz (readiness).
func NewAdminServer(addr string, health *grpchealth.StaticChecker) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		st, err := health.Check(r.Context(), &grpchealth.CheckRequest{})
		if err != nil || st.Status != grpchealth.StatusServing {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
}
