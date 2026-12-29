package observability

import (
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

var httpDurationBuckets = []float64{
	0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10,
}

// Registry stores lightweight thread-safe application metrics exported in Prometheus text format.
type Registry struct {
	mu           sync.RWMutex
	httpRequests map[httpRequestKey]*atomic.Uint64
	httpLatency  map[httpLatencyKey]*histogramValue
	cacheOps     map[twoLabelKey]*atomic.Uint64
	rateLimits   map[twoLabelKey]*atomic.Uint64
	retention    map[string]*atomic.Uint64
}

type httpRequestKey struct {
	method string
	route  string
	status string
}

type httpLatencyKey struct {
	method string
	route  string
}

type twoLabelKey struct {
	first  string
	second string
}

type histogramValue struct {
	mu      sync.Mutex
	buckets []uint64
	count   uint64
	sum     float64
}

// NewRegistry creates an empty metrics Registry.
func NewRegistry() *Registry {
	return &Registry{
		httpRequests: make(map[httpRequestKey]*atomic.Uint64),
		httpLatency:  make(map[httpLatencyKey]*histogramValue),
		cacheOps:     make(map[twoLabelKey]*atomic.Uint64),
		rateLimits:   make(map[twoLabelKey]*atomic.Uint64),
		retention:    make(map[string]*atomic.Uint64),
	}
}

// ObserveHTTPRequest records HTTP request count and duration.
func (r *Registry) ObserveHTTPRequest(method, route string, status int, durationSeconds float64) {
	if r == nil {
		return
	}
	if route == "" {
		route = "unknown"
	}
	reqKey := httpRequestKey{
		method: method,
		route:  route,
		status: strconv.Itoa(status),
	}
	getOrCreateCounter(&r.mu, r.httpRequests, reqKey).Add(1)

	latKey := httpLatencyKey{method: method, route: route}
	hist := r.getOrCreateHistogram(latKey)
	hist.observe(durationSeconds)
}

// ObserveCacheOperation records cache get/set/delete outcomes (hit, miss, ok, error).
func (r *Registry) ObserveCacheOperation(operation, result string) {
	if r == nil {
		return
	}
	getOrCreateCounter(&r.mu, r.cacheOps, twoLabelKey{first: operation, second: result}).Add(1)
}

// ObserveRateLimitDecision records distributed rate limit outcomes per policy scope.
func (r *Registry) ObserveRateLimitDecision(scope, decision string) {
	if r == nil {
		return
	}
	getOrCreateCounter(&r.mu, r.rateLimits, twoLabelKey{first: scope, second: decision}).Add(1)
}

// AddRetentionPurged increments deleted row totals per retained table.
func (r *Registry) AddRetentionPurged(table string, count int64) {
	if r == nil || count <= 0 {
		return
	}
	getOrCreateCounter(&r.mu, r.retention, table).Add(uint64(count))
}

// Handler returns an http.Handler serving metrics in Prometheus text exposition format.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, r.RenderPrometheus())
	})
}

// RenderPrometheus formats all collected metrics in deterministic Prometheus text format.
func (r *Registry) RenderPrometheus() string {
	if r == nil {
		return ""
	}
	var b strings.Builder

	r.mu.RLock()
	reqKeys := make([]httpRequestKey, 0, len(r.httpRequests))
	for k := range r.httpRequests {
		reqKeys = append(reqKeys, k)
	}
	sort.Slice(reqKeys, func(i, j int) bool {
		if reqKeys[i].method != reqKeys[j].method {
			return reqKeys[i].method < reqKeys[j].method
		}
		if reqKeys[i].route != reqKeys[j].route {
			return reqKeys[i].route < reqKeys[j].route
		}
		return reqKeys[i].status < reqKeys[j].status
	})
	if len(reqKeys) > 0 {
		b.WriteString("# HELP teamflow_http_requests_total Total HTTP requests handled.\n")
		b.WriteString("# TYPE teamflow_http_requests_total counter\n")
		for _, k := range reqKeys {
			fmt.Fprintf(&b, "teamflow_http_requests_total{method=%q,route=%q,status=%q} %d\n",
				k.method, k.route, k.status, r.httpRequests[k].Load())
		}
	}

	latKeys := make([]httpLatencyKey, 0, len(r.httpLatency))
	for k := range r.httpLatency {
		latKeys = append(latKeys, k)
	}
	sort.Slice(latKeys, func(i, j int) bool {
		if latKeys[i].method != latKeys[j].method {
			return latKeys[i].method < latKeys[j].method
		}
		return latKeys[i].route < latKeys[j].route
	})
	if len(latKeys) > 0 {
		b.WriteString("# HELP teamflow_http_request_duration_seconds HTTP request latency in seconds.\n")
		b.WriteString("# TYPE teamflow_http_request_duration_seconds histogram\n")
		for _, k := range latKeys {
			buckets, count, sum := r.httpLatency[k].snapshot()
			for idx, bound := range httpDurationBuckets {
				fmt.Fprintf(&b, "teamflow_http_request_duration_seconds_bucket{method=%q,route=%q,le=%q} %d\n",
					k.method, k.route, strconv.FormatFloat(bound, 'f', -1, 64), buckets[idx])
			}
			fmt.Fprintf(&b, "teamflow_http_request_duration_seconds_bucket{method=%q,route=%q,le=\"+Inf\"} %d\n",
				k.method, k.route, count)
			fmt.Fprintf(&b, "teamflow_http_request_duration_seconds_sum{method=%q,route=%q} %g\n",
				k.method, k.route, sum)
			fmt.Fprintf(&b, "teamflow_http_request_duration_seconds_count{method=%q,route=%q} %d\n",
				k.method, k.route, count)
		}
	}

	cacheKeys := sortedTwoLabelKeys(r.cacheOps)
	if len(cacheKeys) > 0 {
		b.WriteString("# HELP teamflow_cache_operations_total Total Redis cache operations by operation and result.\n")
		b.WriteString("# TYPE teamflow_cache_operations_total counter\n")
		for _, k := range cacheKeys {
			fmt.Fprintf(&b, "teamflow_cache_operations_total{operation=%q,result=%q} %d\n",
				k.first, k.second, r.cacheOps[k].Load())
		}
	}

	rlKeys := sortedTwoLabelKeys(r.rateLimits)
	if len(rlKeys) > 0 {
		b.WriteString("# HELP teamflow_rate_limit_decisions_total Total distributed rate limit decisions.\n")
		b.WriteString("# TYPE teamflow_rate_limit_decisions_total counter\n")
		for _, k := range rlKeys {
			fmt.Fprintf(&b, "teamflow_rate_limit_decisions_total{scope=%q,decision=%q} %d\n",
				k.first, k.second, r.rateLimits[k].Load())
		}
	}

	retKeys := make([]string, 0, len(r.retention))
	for k := range r.retention {
		retKeys = append(retKeys, k)
	}
	sort.Strings(retKeys)
	if len(retKeys) > 0 {
		b.WriteString("# HELP teamflow_retention_purged_rows_total Total stale rows deleted by retention cleanup.\n")
		b.WriteString("# TYPE teamflow_retention_purged_rows_total counter\n")
		for _, k := range retKeys {
			fmt.Fprintf(&b, "teamflow_retention_purged_rows_total{table=%q} %d\n",
				k, r.retention[k].Load())
		}
	}
	r.mu.RUnlock()

	return b.String()
}

func (r *Registry) getOrCreateHistogram(key httpLatencyKey) *histogramValue {
	r.mu.RLock()
	h, ok := r.httpLatency[key]
	r.mu.RUnlock()
	if ok {
		return h
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if h, ok = r.httpLatency[key]; ok {
		return h
	}
	h = &histogramValue{buckets: make([]uint64, len(httpDurationBuckets))}
	r.httpLatency[key] = h
	return h
}

func (h *histogramValue) observe(seconds float64) {
	h.mu.Lock()
	h.count++
	h.sum += seconds
	for i, bound := range httpDurationBuckets {
		if seconds <= bound {
			h.buckets[i]++
		}
	}
	h.mu.Unlock()
}

func (h *histogramValue) snapshot() ([]uint64, uint64, float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]uint64, len(h.buckets))
	copy(out, h.buckets)
	return out, h.count, h.sum
}

func getOrCreateCounter[K comparable](mu *sync.RWMutex, m map[K]*atomic.Uint64, key K) *atomic.Uint64 {
	mu.RLock()
	c, ok := m[key]
	mu.RUnlock()
	if ok {
		return c
	}

	mu.Lock()
	defer mu.Unlock()
	if c, ok = m[key]; ok {
		return c
	}
	c = &atomic.Uint64{}
	m[key] = c
	return c
}

func sortedTwoLabelKeys(m map[twoLabelKey]*atomic.Uint64) []twoLabelKey {
	keys := make([]twoLabelKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].first != keys[j].first {
			return keys[i].first < keys[j].first
		}
		return keys[i].second < keys[j].second
	})
	return keys
}
