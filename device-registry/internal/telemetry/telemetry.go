// Package telemetry builds the logger, metrics, tracer and admin (metrics +
// pprof) handler. Nothing here is a package-level singleton: each value is
// created by a provider and passed to its consumers.
package telemetry

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/google/wire"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var ProviderSet = wire.NewSet(NewLogger, NewMetrics, NewTracer, NewAdminMux)

// NewLogger writes JSON logs. Records logged with a traced context carry trace_id and span_id.
func NewLogger() *slog.Logger {
	return slog.New(traceHandler{slog.NewJSONHandler(os.Stdout, nil)})
}

type traceHandler struct{ slog.Handler }

func (h traceHandler) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h traceHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return traceHandler{h.Handler.WithAttrs(a)}
}

func (h traceHandler) WithGroup(name string) slog.Handler {
	return traceHandler{h.Handler.WithGroup(name)}
}

// Metrics uses its own registry, not the Prometheus default one.
type Metrics struct {
	Registry                  *prometheus.Registry
	RequestLatency            *prometheus.HistogramVec
	CacheHits                 prometheus.Counter
	CacheMisses               prometheus.Counter
	PublishFailures           prometheus.Counter
	CacheInvalidationFailures prometheus.Counter
}

func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		Registry: reg,
		RequestLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "device_registry_request_duration_seconds",
			Help: "HTTP request latency by route pattern, method and status.",
		}, []string{"method", "route", "status"}),
		CacheHits:                 prometheus.NewCounter(prometheus.CounterOpts{Name: "device_registry_cache_hits_total", Help: "Device reads served from Redis."}),
		CacheMisses:               prometheus.NewCounter(prometheus.CounterOpts{Name: "device_registry_cache_misses_total", Help: "Device reads that went to PostgreSQL (includes Redis errors)."}),
		PublishFailures:           prometheus.NewCounter(prometheus.CounterOpts{Name: "device_registry_publish_failures_total", Help: "Device events not acknowledged by NATS."}),
		CacheInvalidationFailures: prometheus.NewCounter(prometheus.CounterOpts{Name: "device_registry_cache_invalidation_failures_total", Help: "Cache deletes that failed after a committed write."}),
	}
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.RequestLatency, m.CacheHits, m.CacheMisses, m.PublishFailures, m.CacheInvalidationFailures)
	return m
}

// NewTracer always creates real spans, so logs carry trace IDs. Spans are exported
// only when OTEL_EXPORTER_OTLP_ENDPOINT is set; the OTLP exporter reads that variable itself.
func NewTracer(cfg config.Config) (trace.Tracer, func(), error) {
	var opts []sdktrace.TracerProviderOption
	if cfg.OTLPEndpoint != "" {
		exp, err := otlptracehttp.New(context.Background())
		if err != nil {
			return nil, nil, err
		}
		opts = append(opts, sdktrace.WithBatcher(exp))
	}
	tp := sdktrace.NewTracerProvider(opts...)
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tp.Shutdown(ctx)
	}
	return tp.Tracer("device-registry"), cleanup, nil
}

// NewAdminMux serves /metrics and pprof. It is bound to the internal admin port only.
func NewAdminMux(m *Metrics) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}
