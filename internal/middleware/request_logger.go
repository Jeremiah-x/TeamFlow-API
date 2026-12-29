package middleware

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/jeremiah-x2/teamflow-api/internal/observability"
)

// RequestLogger logs structured JSON request summaries and records HTTP metrics when configured.
func RequestLogger(logger *slog.Logger, metrics *observability.Registry) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			remoteAddr := r.RemoteAddr
			xForwardedFor := r.Header.Values("X-Forwarded-For")
			xRealIP := r.Header.Values("X-Real-IP")
			ww := chiMiddleware.NewWrapResponseWriter(w, r.ProtoMajor)

			next.ServeHTTP(ww, r)

			duration := time.Since(start)
			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}

			routePattern := ""
			if rctx := chi.RouteContext(r.Context()); rctx != nil {
				routePattern = rctx.RoutePattern()
			}
			if routePattern == "" {
				routePattern = r.URL.Path
			}

			if metrics != nil {
				metrics.ObserveHTTPRequest(r.Method, routePattern, status, duration.Seconds())
			}

			reqID := chiMiddleware.GetReqID(r.Context())
			attrs := []any{
				"method", r.Method,
				"route", routePattern,
				"path", r.URL.Path,
				"status", status,
				"bytes", ww.BytesWritten(),
				"duration_ms", duration.Milliseconds(),
			}
			if reqID != "" {
				attrs = append(attrs, "request_id", reqID)
			}

			switch {
			case status >= http.StatusInternalServerError:
				logger.Error("http request completed", attrs...)
			case r.URL.Path == "/health" || r.URL.Path == "/ready":
				logger.Debug("http probe completed", attrs...)
			default:
				logger.Info("http request completed", attrs...)
			}

			if logger.Enabled(r.Context(), slog.LevelDebug) {
				proxyAttrs := []any{
					"method", r.Method,
					"path", r.URL.Path,
					"remote_addr", remoteAddr,
					"x_forwarded_for", xForwardedFor,
					"x_real_ip", xRealIP,
				}
				if reqID != "" {
					proxyAttrs = append(proxyAttrs, "request_id", reqID)
				}
				logger.Debug("http request proxy headers", proxyAttrs...)
			}
		})
	}
}
