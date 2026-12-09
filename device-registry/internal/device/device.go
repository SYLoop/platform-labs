// Package device holds the registry's domain types. It imports nothing from
// this module, so every layer can depend on it.
package device

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

var (
	ErrNotFound = errors.New("device not found")
	ErrConflict = errors.New("conflict")
	ErrInvalid  = errors.New("invalid input")
)

type Status string

const (
	StatusActive         Status = "active"
	StatusFaulted        Status = "faulted"
	StatusDecommissioned Status = "decommissioned"
)

// Valid reports whether s is a known lifecycle status.
func (s Status) Valid() bool {
	return s == StatusActive || s == StatusFaulted || s == StatusDecommissioned
}

type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// State is the mutable part of a device, replaced as a whole on every state update.
type State struct {
	Status   Status   `json:"status"`
	Battery  int      `json:"battery"`
	Position Position `json:"position"`
	Error    string   `json:"error"`
}

type Device struct {
	ID        string    `json:"id"`
	FleetID   string    `json:"fleet_id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	State     State     `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewDevice is the registration request. The ID is chosen by the client and
// uses the same pattern as the fleet-reliability-lab event schema (device_id).
type NewDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// EventType names the device event published on every write.
type EventType string

const (
	EventRegistered     EventType = "registered"
	EventStateChanged   EventType = "state-changed"
	EventDecommissioned EventType = "decommissioned"
)

// Event is what the registry hands to the publisher after a committed write.
type Event struct {
	Type        EventType
	Device      Device
	At          time.Time
	TraceParent string
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,31}$`)

// ValidID checks fleet and device identifiers. They are also NATS subject tokens, so the pattern excludes dots and wildcards.
func ValidID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("%w: id %q must match %s", ErrInvalid, id, idPattern)
	}
	return nil
}

func (n NewDevice) Validate() error {
	if err := ValidID(n.ID); err != nil {
		return err
	}
	if n.Name == "" || len(n.Name) > 64 {
		return fmt.Errorf("%w: name must be 1-64 characters", ErrInvalid)
	}
	if n.Kind == "" || len(n.Kind) > 32 {
		return fmt.Errorf("%w: kind must be 1-32 characters", ErrInvalid)
	}
	return nil
}

// Validate accepts only the statuses a state update may set. Decommissioning
// goes through its own endpoint.
func (s State) Validate() error {
	if s.Status != StatusActive && s.Status != StatusFaulted {
		return fmt.Errorf("%w: state status must be active or faulted", ErrInvalid)
	}
	if s.Battery < 0 || s.Battery > 100 {
		return fmt.Errorf("%w: battery must be 0-100", ErrInvalid)
	}
	if len(s.Error) > 256 {
		return fmt.Errorf("%w: error must be at most 256 characters", ErrInvalid)
	}
	return nil
}
