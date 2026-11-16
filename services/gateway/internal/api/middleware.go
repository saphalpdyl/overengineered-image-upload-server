package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/saphal/overengineered-image-upload-api/pkg/connectx"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += int64(n)
	return n, err
}

// withRequestLog assigns a request ID (propagated to every downstream RPC
// via connectx) and writes one access-log line per request.
func (a *API) withRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(connectx.RequestIDHeader)
		if id == "" || len(id) > 128 {
			id = uuid.NewString()
		}
		w.Header().Set(connectx.RequestIDHeader, id)
		r = r.WithContext(connectx.WithRequestID(r.Context(), id))

		rec := &statusRecorder{ResponseWriter: w}
		start := time.Now()
		defer func() {
			if p := recover(); p != nil {
				a.log.ErrorContext(r.Context(), "panic", "panic", p, "request_id", id)
				if rec.status == 0 {
					http.Error(rec, `{"error":{"code":"internal","message":"internal error"}}`, http.StatusInternalServerError)
				}
			}
			a.log.InfoContext(r.Context(), "http",
				"method", r.Method, "path", r.URL.Path, "status", rec.status,
				"bytes", rec.bytes, "duration", time.Since(start), "request_id", id)
		}()
		next.ServeHTTP(rec, r)
	})
}
