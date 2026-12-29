package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func decodeJSONLines(t *testing.T, raw string) []map[string]any {
	t.Helper()
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	lines := strings.Split(trimmed, "\n")
	out := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("failed to decode log line %q: %v", line, err)
		}
		out = append(out, entry)
	}
	return out
}

func TestRequestLogger_ProxyDiagnosticsOnlyAtDebug(t *testing.T) {
	t.Run("info level does not emit remote_addr or forwarding headers", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))

		h := RequestLogger(logger, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/organizations", nil)
		req.RemoteAddr = "10.0.1.25:43210"
		req.Header.Add("X-Forwarded-For", "203.0.113.10")
		req.Header.Add("X-Real-IP", "203.0.113.10")
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)

		entries := decodeJSONLines(t, buf.String())
		if len(entries) != 1 {
			t.Fatalf("expected 1 log line at INFO, got %d (%s)", len(entries), buf.String())
		}
		entry := entries[0]
		if entry["level"] != "INFO" || entry["msg"] != "http request completed" {
			t.Fatalf("unexpected INFO log entry: %+v", entry)
		}
		for _, forbidden := range []string{"remote_addr", "x_forwarded_for", "x_real_ip"} {
			if _, exists := entry[forbidden]; exists {
				t.Fatalf("did not expect %q in INFO log entry: %+v", forbidden, entry)
			}
		}
	})

	t.Run("debug level captures pre-handler remote_addr and all proxy header values without changing INFO entry", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

		h := RequestLogger(logger, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Mutate request values downstream to confirm capture occurred before next.ServeHTTP.
			r.RemoteAddr = "127.0.0.1:9999"
			r.Header.Set("X-Forwarded-For", "198.51.100.1")
			r.Header.Set("X-Real-IP", "198.51.100.1")
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/organizations", nil)
		req.RemoteAddr = "10.0.2.15:51234"
		req.Header.Add("X-Forwarded-For", "203.0.113.10")
		req.Header.Add("X-Forwarded-For", "10.0.2.10")
		req.Header.Add("X-Real-IP", "203.0.113.10")
		req.Header.Add("X-Real-IP", "203.0.113.11")
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)

		entries := decodeJSONLines(t, buf.String())
		if len(entries) != 2 {
			t.Fatalf("expected 2 log lines at DEBUG (INFO request + DEBUG proxy), got %d (%s)", len(entries), buf.String())
		}

		infoEntry := entries[0]
		if infoEntry["level"] != "INFO" || infoEntry["msg"] != "http request completed" {
			t.Fatalf("unexpected first entry: %+v", infoEntry)
		}
		for _, forbidden := range []string{"remote_addr", "x_forwarded_for", "x_real_ip"} {
			if _, exists := infoEntry[forbidden]; exists {
				t.Fatalf("did not expect %q in INFO log entry: %+v", forbidden, infoEntry)
			}
		}

		debugEntry := entries[1]
		if debugEntry["level"] != "DEBUG" || debugEntry["msg"] != "http request proxy headers" {
			t.Fatalf("unexpected second entry: %+v", debugEntry)
		}
		if debugEntry["remote_addr"] != "10.0.2.15:51234" {
			t.Fatalf("expected remote_addr 10.0.2.15:51234, got %v", debugEntry["remote_addr"])
		}
		if !reflect.DeepEqual(debugEntry["x_forwarded_for"], []any{"203.0.113.10", "10.0.2.10"}) {
			t.Fatalf("unexpected x_forwarded_for values: %#v", debugEntry["x_forwarded_for"])
		}
		if !reflect.DeepEqual(debugEntry["x_real_ip"], []any{"203.0.113.10", "203.0.113.11"}) {
			t.Fatalf("unexpected x_real_ip values: %#v", debugEntry["x_real_ip"])
		}
	})
}
