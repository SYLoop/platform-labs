package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// setupTracing exports spans over OTLP/HTTP only when
// OTEL_EXPORTER_OTLP_ENDPOINT is set (in-cluster: the Alloy DaemonSet ->
// Tempo). Service name and sampler come from the standard OTEL_* env vars.
// Without the endpoint the global provider stays a no-op.
func setupTracing(ctx context.Context) (func(context.Context) error, error) {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}
	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	return tp.Shutdown, nil
}

// traced wraps the public API in a server span (renamed to the route by api.wrap).
func traced(h http.Handler) http.Handler { return otelhttp.NewHandler(h, "http") }

// traceLogHandler adds trace_id/span_id to log records written with a
// context that carries a sampled span (Loki -> Tempo correlation).
type traceLogHandler struct{ slog.Handler }

func (h traceLogHandler) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h traceLogHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return traceLogHandler{h.Handler.WithAttrs(a)}
}

func (h traceLogHandler) WithGroup(n string) slog.Handler {
	return traceLogHandler{h.Handler.WithGroup(n)}
}
