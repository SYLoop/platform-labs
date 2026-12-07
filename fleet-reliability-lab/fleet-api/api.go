// Package fleetapi is the lab HTTP API. 4xx responses count as good for the
// availability SLO; 5xx do not.
package fleetapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/fleetstore"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
)

// Command is one accepted command-v1.
type Command struct {
	ID       string          `json:"command_id"`
	DeviceID string          `json:"device_id"`
	Status   string          `json:"status"`
	Payload  json.RawMessage `json:"payload"`
}

// API serves /v1.
type API struct {
	Store   *fleetstore.Store
	Schemas *contract.Validator
	Pub     sink.Sink
	Site    string
	Ready   func() error

	mu   sync.Mutex
	cmds map[string]Command

	reg      *prometheus.Registry
	duration *prometheus.HistogramVec
}

// New builds an API. Pub may be nil in tests that only check validation.
func New(store *fleetstore.Store, schemas *contract.Validator, pub sink.Sink) *API {
	reg := prometheus.NewRegistry()
	h := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "http_server_request_duration_seconds",
		Help:    "HTTP latency. status_code is the response class label used by the availability SLO.",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "status_code"})
	reg.MustRegister(h)
	return &API{
		Store: store, Schemas: schemas, Pub: pub, Site: "lab",
		Ready: func() error { return nil }, cmds: map[string]Command{},
		reg: reg, duration: h,
	}
}

// Handler is the HTTP handler, including /metrics.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if err := a.Ready(); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/metrics", promhttp.HandlerFor(a.reg, promhttp.HandlerOpts{}))
	mux.HandleFunc("/v1/", a.route)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &codeRecorder{ResponseWriter: w, code: 200}
		mux.ServeHTTP(rw, r)
		a.duration.WithLabelValues(r.Method, codeClass(rw.code)).Observe(time.Since(start).Seconds())
	})
}

func (a *API) route(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	switch {
	case path == "devices" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, a.Store.List())
	case path == "fleet/summary" && r.Method == http.MethodGet:
		fresh, stale := a.Store.Sample(time.Now())
		writeJSON(w, http.StatusOK, map[string]int{"fresh": fresh, "stale": stale, "devices": fresh + stale})
	case strings.HasPrefix(path, "devices/") && strings.HasSuffix(path, "/commands") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "devices/"), "/commands")
		a.postCommand(w, r, id)
	case strings.HasPrefix(path, "devices/") && strings.HasSuffix(path, "/twin") && r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "devices/"), "/twin")
		d, ok := a.Store.Get(id)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, d)
	case strings.HasPrefix(path, "devices/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(path, "devices/")
		d, ok := a.Store.Get(id)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, d)
	case strings.HasPrefix(path, "commands/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(path, "commands/")
		a.mu.Lock()
		cmd, ok := a.cmds[id]
		a.mu.Unlock()
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, cmd)
	default:
		http.NotFound(w, r)
	}
}

func (a *API) postCommand(w http.ResponseWriter, r *http.Request, deviceID string) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, contract.MaxCommandSize+1))
	if err != nil {
		http.Error(w, "body", http.StatusBadRequest)
		return
	}
	if err := a.Schemas.Validate("command-v1", raw); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var body struct {
		CommandID string `json:"command_id"`
	}
	_ = json.Unmarshal(raw, &body)
	topic, err := contract.ParseTopic("fleet/v1/" + a.Site + "/" + deviceID + "/cmd")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	env, err := contract.BuildEnvelope("fleet-api", topic, raw, time.Now().UTC(), "", "")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	encoded, _ := json.Marshal(env)
	if a.Pub != nil {
		if err := a.Pub.Publish(r.Context(), sink.Message{Subject: topic.NATSSubject(), Body: encoded, MsgID: deviceID + ":cmd:" + body.CommandID}); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	cmd := Command{ID: body.CommandID, DeviceID: deviceID, Status: "published", Payload: raw}
	a.mu.Lock()
	a.cmds[cmd.ID] = cmd
	a.mu.Unlock()
	writeJSON(w, http.StatusAccepted, cmd)
}

func codeClass(code int) string {
	switch {
	case code >= 500:
		return "500"
	case code >= 400:
		return "400"
	default:
		return "200"
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type codeRecorder struct {
	http.ResponseWriter
	code int
}

func (c *codeRecorder) WriteHeader(code int) {
	c.code = code
	c.ResponseWriter.WriteHeader(code)
}
