// Package natsbus publishes device events to NATS. Subjects and the envelope
// follow fleet-reliability-lab/contracts (asyncapi.yaml and event-v1), written
// as NATS dot-subjects: fleet.v1.<fleet_id>.<device_id>.events. The schema is in
// device-registry/contracts/events/.
package natsbus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/google/wire"
	"github.com/nats-io/nats.go"
)

var ErrNotConnected = errors.New("nats: not connected")

var ProviderSet = wire.NewSet(Open)

type Publisher struct {
	nc *nats.Conn
}

// Open does not require NATS at startup. The connection retries in the background
// and Publish reports ErrNotConnected while it is down.
func Open(cfg config.Config) (*Publisher, func(), error) {
	nc, err := nats.Connect(cfg.NATSURL,
		nats.Name("device-registry"),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("nats: %w", err)
	}
	return &Publisher{nc: nc}, nc.Close, nil
}

// envelope mirrors event-v1 from the fleet-reliability-lab contract.
type envelope struct {
	SchemaVersion int           `json:"schema_version"`
	EventType     string        `json:"event_type"`
	FleetID       string        `json:"fleet_id"`
	DeviceID      string        `json:"device_id"`
	TS            time.Time     `json:"ts"`
	Data          device.Device `json:"data"`
	Traceparent   string        `json:"traceparent,omitempty"`
}

// Publish waits for the server to acknowledge the message (flush), so a
// failure is reported to the caller rather than sitting in the client buffer.
func (p *Publisher) Publish(ctx context.Context, e device.Event) error {
	if p.nc.Status() != nats.CONNECTED {
		return ErrNotConnected
	}
	body, err := json.Marshal(envelope{
		SchemaVersion: 1,
		EventType:     string(e.Type),
		FleetID:       e.Device.FleetID,
		DeviceID:      e.Device.ID,
		TS:            e.At,
		Data:          e.Device,
		Traceparent:   e.TraceParent,
	})
	if err != nil {
		return err
	}
	subject := fmt.Sprintf("fleet.v1.%s.%s.events", e.Device.FleetID, e.Device.ID)
	if err := p.nc.Publish(subject, body); err != nil {
		return err
	}
	// A bounded flush keeps a NATS outage from stalling the request.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return p.nc.FlushWithContext(ctx)
}
