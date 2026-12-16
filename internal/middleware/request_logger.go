package middleware

import (
	"log/slog"
	"net/http"
)

func RequestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
		// slog.SetDefault(logger)
		slog.Info(r.Method)
		slog.Info(r.URL.Path)
		slog.Info(r.Header.Get("User-Agent"))
		next.ServeHTTP(w, r)
	})
}
