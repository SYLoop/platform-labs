// Package sink publishes the same envelope to NATS today and to Pub/Sub when gate G-1 opens.
package sink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
)

// ErrGateG1 is returned when PUBSUB_MODE=live. This build does not call GCP.
var ErrGateG1 = errors.New("gate G-1 is closed: Pub/Sub live mode needs a GCP project and is not called from this build")

// Message is one publish.
type Message struct {
	Subject string
	Body    []byte
	MsgID   string
}

// Sink accepts envelopes. Implementations must be safe for concurrent Publish.
type Sink interface {
	Name() string
	Publish(ctx context.Context, msg Message) error
}

// Record is a captured publish from Memory or the Pub/Sub fake.
type Record struct {
	Subject string
	Body    []byte
	MsgID   string
}

// Memory stores publishes. Tests use it as the NATS stand-in.
type Memory struct {
	mu   sync.Mutex
	Recs []Record
}

func (m *Memory) Name() string { return "memory" }

func (m *Memory) Publish(_ context.Context, msg Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Recs = append(m.Recs, Record{Subject: msg.Subject, Body: append([]byte(nil), msg.Body...), MsgID: msg.MsgID})
	return nil
}

// Snapshot copies the captured records.
func (m *Memory) Snapshot() []Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Record, len(m.Recs))
	copy(out, m.Recs)
	return out
}

// PubSub is the G-1 adapter.
//
//	off      do nothing
//	dry-run  append the envelope to a local file and memory; no network
//	fake     keep the envelope in memory (a stand-in for the emulator)
//	live     return ErrGateG1
type PubSub struct {
	Mode string
	Path string
	mu   sync.Mutex
	Recs []Record
}

func (p *PubSub) Name() string { return "pubsub-" + p.Mode }

func (p *PubSub) Publish(_ context.Context, msg Message) error {
	switch p.Mode {
	case "", "off":
		return nil
	case "dry-run", "fake":
		rec := Record{Subject: msg.Subject, Body: append([]byte(nil), msg.Body...), MsgID: msg.MsgID}
		p.mu.Lock()
		p.Recs = append(p.Recs, rec)
		path := p.Path
		p.mu.Unlock()
		if p.Mode == "dry-run" && path != "" {
			f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err != nil {
				return err
			}
			defer f.Close()
			line, err := json.Marshal(rec)
			if err != nil {
				return err
			}
			if _, err := f.Write(append(line, '\n')); err != nil {
				return err
			}
		}
		return nil
	case "live":
		return ErrGateG1
	default:
		return fmt.Errorf("unknown pubsub mode %q", p.Mode)
	}
}
