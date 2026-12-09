// Package httpapi is the JSON HTTP API. Handlers depend on the Registry
// interface below, not on the registry service or any store.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/SYProds/platform-labs/device-registry/internal/telemetry"
	"github.com/go-chi/chi/v5"
	"github.com/google/wire"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type Registry interface {
	Register(ctx context.Context, fleet string, in device.NewDevice) (device.Device, error)
	Get(ctx context.Context, fleet, id string) (device.Device, error)
	List(ctx context.Context, fleet string, status device.Status) ([]device.Device, error)
	UpdateState(ctx context.Context, fleet, id string, st device.State) (device.Device, error)
	Decommission(ctx context.Context, fleet, id string) (device.Device, error)
}

var ProviderSet = wire.NewSet(New)

type handler struct {
	reg  Registry
	keys map[string]string
	log  *slog.Logger
}

// New returns the API router. /healthz is open; everything under /v1 requires an X-API-Key for its fleet.
func New(reg Registry, cfg config.Config, m *telemetry.Metrics, tr trace.Tracer, log *slog.Logger) *chi.Mux {
	h := &handler{reg: reg, keys: cfg.APIKeys, log: log}
	r := chi.NewRouter()
	r.Use(observe(m, tr, log))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Route("/v1/fleets/{fleet}/devices", func(r chi.Router) {
		r.Use(h.authorize)
		r.Post("/", h.register)
		r.Get("/", h.list)
		r.Get("/{id}", h.get)
		r.Put("/{id}/state", h.updateState)
		r.Delete("/{id}", h.decommission)
	})
	return r
}

// observe is the one place that records latency, the request span and the access log.
func observe(m *telemetry.Metrics, tr trace.Tracer, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, span := tr.Start(r.Context(), "http.request")
			defer span.End()
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r.WithContext(ctx))
			// The route pattern is only known after routing, so read it after the handler returns.
			route := chi.RouteContext(ctx).RoutePattern()
			elapsed := time.Since(start)
			m.RequestLatency.WithLabelValues(r.Method, route, strconv.Itoa(rec.status)).Observe(elapsed.Seconds())
			span.SetAttributes(attribute.String("http.route", route), attribute.Int("http.status_code", rec.status))
			log.InfoContext(ctx, "request", "method", r.Method, "route", route, "status", rec.status, "duration_ms", elapsed.Milliseconds())
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (h *handler) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fleet, ok := h.fleetFor(r.Header.Get("X-API-Key"))
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing or unknown API key")
			return
		}
		if fleet != chi.URLParam(r, "fleet") {
			writeError(w, http.StatusForbidden, "API key is not valid for this fleet")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fleetFor compares in constant time so key checks do not leak timing.
func (h *handler) fleetFor(key string) (string, bool) {
	if key == "" {
		return "", false
	}
	found, fleet := false, ""
	for k, f := range h.keys {
		if subtle.ConstantTimeCompare([]byte(k), []byte(key)) == 1 {
			found, fleet = true, f
		}
	}
	return fleet, found
}

func (h *handler) register(w http.ResponseWriter, r *http.Request) {
	var in device.NewDevice
	if !decode(w, r, &in) {
		return
	}
	d, err := h.reg.Register(r.Context(), chi.URLParam(r, "fleet"), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	devices, err := h.reg.List(r.Context(), chi.URLParam(r, "fleet"), device.Status(r.URL.Query().Get("status")))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	d, err := h.reg.Get(r.Context(), chi.URLParam(r, "fleet"), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (h *handler) updateState(w http.ResponseWriter, r *http.Request) {
	var st device.State
	if !decode(w, r, &st) {
		return
	}
	d, err := h.reg.UpdateState(r.Context(), chi.URLParam(r, "fleet"), chi.URLParam(r, "id"), st)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (h *handler) decommission(w http.ResponseWriter, r *http.Request) {
	d, err := h.reg.Decommission(r.Context(), chi.URLParam(r, "fleet"), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (h *handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, device.ErrNotFound):
		writeError(w, http.StatusNotFound, "device not found")
	case errors.Is(err, device.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, device.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		h.log.ErrorContext(r.Context(), "request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
