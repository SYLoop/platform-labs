// Package pdsink is a local stand-in for the PagerDuty Events API v2.
// Responses are labelled not-pagerduty. An incident id stored here is not a
// PagerDuty incident id and is not gate G-2 evidence.
package pdsink

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

// Incident is one accepted Events API v2 body.
type Incident struct {
	ReceivedAt  time.Time       `json:"received_at"`
	RoutingKey  string          `json:"routing_key,omitempty"`
	EventAction string          `json:"event_action"`
	DedupKey    string          `json:"dedup_key"`
	Body        json.RawMessage `json:"body"`
	Evidence    string          `json:"evidence"`
}

// Server stores incidents in memory.
type Server struct {
	mu        sync.Mutex
	Incidents []Incident
}

// Handler returns the HTTP handler. POST /v2/enqueue matches Events API v2.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/enqueue", s.enqueue)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeNotPD(w)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/incidents", s.list)
	return mux
}

func (s *Server) enqueue(w http.ResponseWriter, r *http.Request) {
	writeNotPD(w)
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 512*1024))
	if err != nil {
		http.Error(w, "body", http.StatusBadRequest)
		return
	}
	var body struct {
		RoutingKey  string `json:"routing_key"`
		EventAction string `json:"event_action"`
		DedupKey    string `json:"dedup_key"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.EventAction == "" {
		http.Error(w, "invalid events api v2 body", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.Incidents = append(s.Incidents, Incident{
		ReceivedAt: time.Now().UTC(), RoutingKey: body.RoutingKey,
		EventAction: body.EventAction, DedupKey: body.DedupKey,
		Body: raw, Evidence: "not-pagerduty",
	})
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"status":"success","message":"stored by pd-sink; not a PagerDuty incident","dedup_key":"` + body.DedupKey + `"}`))
}

func (s *Server) list(w http.ResponseWriter, _ *http.Request) {
	writeNotPD(w)
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.Incidents)
}

func writeNotPD(w http.ResponseWriter) {
	w.Header().Set("X-Fleetlab-Evidence", "not-pagerduty")
}
