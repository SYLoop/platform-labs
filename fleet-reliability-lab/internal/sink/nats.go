package sink

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Stream is one JetStream stream the bridge ensures on startup.
type Stream struct {
	Name       string
	Subjects   []string
	MaxAge     time.Duration
	MaxBytes   int64
	Duplicates time.Duration
}

// LabStreams are the single-node streams from the design. Replicas is always 1.
func LabStreams() []Stream {
	return []Stream{
		{Name: "FLEET_TS", Subjects: []string{"fleet.v1.telemetry.>"}, MaxAge: 24 * time.Hour, MaxBytes: 2 << 30, Duplicates: 2 * time.Minute},
		{Name: "FLEET_STATE", Subjects: []string{"fleet.v1.state.>", "fleet.v1.status.>"}, MaxAge: 7 * 24 * time.Hour, MaxBytes: 512 << 20},
		{Name: "FLEET_EVENTS", Subjects: []string{"fleet.v1.events.>"}, MaxAge: 30 * 24 * time.Hour, MaxBytes: 1 << 30},
		{Name: "FLEET_CMDACK", Subjects: []string{"fleet.v1.cmdack.>"}, MaxAge: 7 * 24 * time.Hour, MaxBytes: 256 << 20},
		{Name: "FLEET_CFG", Subjects: []string{"fleet.v1.config.>"}, MaxAge: 30 * 24 * time.Hour, MaxBytes: 256 << 20},
		{Name: "FLEET_CMD", Subjects: []string{"fleet.v1.cmd.>"}, MaxAge: 7 * 24 * time.Hour, MaxBytes: 256 << 20},
		{Name: "FLEET_DLQ", Subjects: []string{"fleet.v1.dlq.>"}, MaxAge: 30 * 24 * time.Hour, MaxBytes: 512 << 20},
	}
}

// NATS publishes to a single-node JetStream server.
type NATS struct {
	js  jetstream.JetStream
	raw *nats.Conn
}

// ConnectNATS dials url and ensures the lab streams. Storage is file, replicas 1.
func ConnectNATS(ctx context.Context, url string) (*NATS, error) {
	nc, err := nats.Connect(url, nats.Name("ingest-bridge"))
	if err != nil {
		return nil, err
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, err
	}
	n := &NATS{js: js, raw: nc}
	for _, s := range LabStreams() {
		dup := s.Duplicates
		if dup == 0 {
			dup = 2 * time.Minute
		}
		_, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
			Name: s.Name, Subjects: s.Subjects, Storage: jetstream.FileStorage,
			Replicas: 1, MaxAge: s.MaxAge, MaxBytes: s.MaxBytes, Duplicates: dup,
		})
		if err != nil {
			nc.Close()
			return nil, fmt.Errorf("stream %s: %w", s.Name, err)
		}
	}
	return n, nil
}

func (n *NATS) Name() string { return "nats" }

func (n *NATS) Publish(ctx context.Context, msg Message) error {
	m := &nats.Msg{Subject: msg.Subject, Data: msg.Body, Header: nats.Header{}}
	if msg.MsgID != "" {
		m.Header.Set("Nats-Msg-Id", msg.MsgID)
	}
	_, err := n.js.PublishMsg(ctx, m)
	return err
}

// Close drains the connection.
func (n *NATS) Close() {
	if n.raw != nil {
		n.raw.Close()
	}
}
