package observability

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseLogLevel(t *testing.T) {
	cases := []struct {
		raw     string
		want    slog.Level
		wantErr bool
	}{
		{raw: "", want: slog.LevelInfo},
		{raw: "debug", want: slog.LevelDebug},
		{raw: "INFO", want: slog.LevelInfo},
		{raw: "warn", want: slog.LevelWarn},
		{raw: "warning", want: slog.LevelWarn},
		{raw: "error", want: slog.LevelError},
		{raw: "verbose", wantErr: true},
	}

	for _, tc := range cases {
		got, err := ParseLogLevel(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParseLogLevel(%q): expected error, got nil", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseLogLevel(%q): unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("ParseLogLevel(%q): got %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestNewJSONLogger(t *testing.T) {
	var buf bytes.Buffer
	logger := NewJSONLogger(slog.LevelInfo, &buf)

	logger.Debug("debug suppressed")
	logger.Info("api booted", "port", 8080)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 JSON log line, got %d (%q)", len(lines), buf.String())
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &decoded); err != nil {
		t.Fatalf("expected valid JSON log output: %v", err)
	}
	if decoded["msg"] != "api booted" {
		t.Fatalf("unexpected msg field: %v", decoded["msg"])
	}
	if decoded["level"] != "INFO" {
		t.Fatalf("unexpected level field: %v", decoded["level"])
	}
}

func TestRegistry_PrometheusHandler(t *testing.T) {
	reg := NewRegistry()
	reg.ObserveHTTPRequest("GET", "/health", 200, 0.012)
	reg.ObserveHTTPRequest("GET", "/health", 503, 0.025)
	reg.ObserveCacheOperation("get", "hit")
	reg.ObserveCacheOperation("get", "miss")
	reg.ObserveRateLimitDecision("auth_ip", "allowed")
	reg.ObserveRateLimitDecision("auth_ip", "denied")
	reg.AddRetentionPurged("outbox_events", 15)

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/internal/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("expected Prometheus text content type, got %q", ct)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`teamflow_http_requests_total{method="GET",route="/health",status="200"} 1`,
		`teamflow_http_requests_total{method="GET",route="/health",status="503"} 1`,
		`teamflow_http_request_duration_seconds_count{method="GET",route="/health"} 2`,
		`teamflow_cache_operations_total{operation="get",result="hit"} 1`,
		`teamflow_cache_operations_total{operation="get",result="miss"} 1`,
		`teamflow_rate_limit_decisions_total{scope="auth_ip",decision="allowed"} 1`,
		`teamflow_rate_limit_decisions_total{scope="auth_ip",decision="denied"} 1`,
		`teamflow_retention_purged_rows_total{table="outbox_events"} 15`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing Prometheus line %q in:\n%s", want, body)
		}
	}
}
