package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Registry хранит метрики в формате, совместимом с Victoria Metrics (Prometheus exposition).
type Registry struct {
	mu         sync.Mutex
	counters   map[string]uint64
	histograms map[string]*histogram
}

type histogram struct {
	buckets []float64
	counts  []uint64
	sum     float64
	count   uint64
}

func NewRegistry() *Registry {
	return &Registry{
		counters:   make(map[string]uint64),
		histograms: make(map[string]*histogram),
	}
}

func (r *Registry) IncCounter(name string, delta uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.counters[name] += delta
}

func (r *Registry) ObserveHistogram(name string, value float64, buckets []float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, ok := r.histograms[name]
	if !ok {
		h = &histogram{buckets: buckets, counts: make([]uint64, len(buckets)+1)}
		r.histograms[name] = h
	}
	h.sum += value
	h.count++
	for i, upper := range buckets {
		if value <= upper {
			h.counts[i]++
			return
		}
	}
	h.counts[len(buckets)]++
}

func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		body := r.expose()
		_, _ = w.Write([]byte(body))
	})
}

func (r *Registry) expose() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	var b strings.Builder

	names := make([]string, 0, len(r.counters))
	for n := range r.counters {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "# TYPE %s counter\n%s %d\n", n, n, r.counters[n])
	}

	hnames := make([]string, 0, len(r.histograms))
	for n := range r.histograms {
		hnames = append(hnames, n)
	}
	sort.Strings(hnames)
	for _, n := range hnames {
		h := r.histograms[n]
		fmt.Fprintf(&b, "# TYPE %s histogram\n", n)
		cumulative := uint64(0)
		for i, upper := range h.buckets {
			cumulative += h.counts[i]
			fmt.Fprintf(&b, "%s_bucket{le=\"%g\"} %d\n", n, upper, cumulative)
		}
		cumulative += h.counts[len(h.buckets)]
		fmt.Fprintf(&b, "%s_bucket{le=\"+Inf\"} %d\n", n, cumulative)
		fmt.Fprintf(&b, "%s_sum %g\n", n, h.sum)
		fmt.Fprintf(&b, "%s_count %d\n", n, h.count)
	}

	return b.String()
}

var DefaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// EndpointMetrics — 4 счётчика на ручку + гистограмма длительности.
type EndpointMetrics struct {
	registry *Registry
	prefix   string
}

func NewEndpointMetrics(registry *Registry, prefix string) *EndpointMetrics {
	return &EndpointMetrics{registry: registry, prefix: prefix}
}

func (e *EndpointMetrics) Record(status int, duration time.Duration) {
	e.registry.IncCounter(e.prefix+"_request_total", 1)

	switch {
	case status >= 500:
		e.registry.IncCounter(e.prefix+"_request_server_error_total", 1)
		e.registry.IncCounter("http_server_errors_total", 1)
	case status >= 400:
		e.registry.IncCounter(e.prefix+"_request_client_error_total", 1)
		e.registry.IncCounter("http_client_errors_total", 1)
	default:
		e.registry.IncCounter(e.prefix+"_request_success_total", 1)
	}

	e.registry.ObserveHistogram(
		e.prefix+"_request_duration_seconds",
		duration.Seconds(),
		DefaultBuckets,
	)
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (w *responseWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func Instrument(registry *Registry, prefix string, next http.Handler) http.Handler {
	ep := NewEndpointMetrics(registry, prefix)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		status := rw.status
		if status == 0 {
			status = http.StatusOK
		}
		ep.Record(status, time.Since(start))
	})
}
