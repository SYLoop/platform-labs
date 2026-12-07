// Package fleetstore is the in-memory device shadow. Postgres DDL is in deploy/sql.
// This process-local store is what the unit tests and the single-process API use.
package fleetstore

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
)

// Device is the last accepted shadow for one device.
type Device struct {
	ID              string
	Site            string
	Class           string
	Enabled         bool
	Seq             uint64
	Online          bool
	LastSeen        time.Time
	State           json.RawMessage
	DesiredVersion  int64
	ReportedVersion int64
}

// Store is safe for concurrent readers.
type Store struct {
	mu      sync.Mutex
	devices map[string]*Device
}

// New returns an empty store.
func New() *Store {
	return &Store{devices: map[string]*Device{}}
}

// Register adds an enabled device. A second call with the same id is a no-op.
func (s *Store) Register(id, site, class string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.devices[id]; ok {
		return
	}
	s.devices[id] = &Device{ID: id, Site: site, Class: class, Enabled: true}
}

// Apply keeps a telemetry or state envelope only when seq is newer.
func (s *Store) Apply(env contract.Envelope, received time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[env.DeviceID]
	if !ok {
		d = &Device{ID: env.DeviceID, Site: env.Site, Class: "virtual", Enabled: true}
		s.devices[env.DeviceID] = d
	}
	if env.Seq != 0 && d.Seq != 0 && env.Seq <= d.Seq && env.Channel != "status" {
		return false
	}
	if env.Seq > d.Seq {
		d.Seq = env.Seq
	}
	d.LastSeen = received
	d.State = append(json.RawMessage(nil), env.Payload...)
	if env.Channel == "status" {
		var body struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(env.Payload, &body)
		d.Online = body.State == "online"
	} else {
		d.Online = true
	}
	return true
}

// KillFraction marks the first fraction of devices stale by rewinding LastSeen.
// It returns how many devices were marked. This is the FI-01 hook.
func (s *Store) KillFraction(frac float64, now time.Time) int {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.devices))
	for id, d := range s.devices {
		if d.Enabled {
			ids = append(ids, id)
		}
	}
	// Stable order so tests are deterministic.
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j] < ids[j-1]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
	n := int(float64(len(ids))*frac + 0.5)
	for i := 0; i < n; i++ {
		d := s.devices[ids[i]]
		d.Online = false
		d.LastSeen = now.Add(-time.Hour)
	}
	return n
}

// Sample counts enabled devices seen within 30s.
func (s *Store) Sample(now time.Time) (fresh, stale int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devices {
		if !d.Enabled {
			continue
		}
		if !d.LastSeen.IsZero() && now.Sub(d.LastSeen) < 30*time.Second {
			fresh++
		} else {
			stale++
		}
	}
	return fresh, stale
}

// List returns a snapshot.
func (s *Store) List() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Device, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, *d)
	}
	return out
}

// Get returns one device.
func (s *Store) Get(id string) (Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[id]
	if !ok {
		return Device{}, false
	}
	return *d, true
}
