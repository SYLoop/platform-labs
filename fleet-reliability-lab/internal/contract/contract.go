// Package contract is the fleet/v1 topic tree, JSON Schemas, and envelope v1.
package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

const (
	SchemaVersion    = 1
	EnvelopeVersion  = "1"
	MaxTelemetrySize = 4 * 1024
	MaxCommandSize   = 16 * 1024
	MaxEnvelopeSize  = 128 * 1024
	ClockSkewLimit   = 2 * time.Second
)

var (
	siteRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,15}$`)
	devRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,31}$`)

	channelBySuffix = map[string]string{
		"telemetry":       "telemetry",
		"state":           "state",
		"events":          "events",
		"cmd":             "cmd",
		"cmd-ack":         "cmdack",
		"config/desired":  "config.desired",
		"config/reported": "config.reported",
		"status":          "status",
	}
	schemaByChannel = map[string]string{
		"telemetry":       "telemetry-v1",
		"state":           "state-v1",
		"events":          "event-v1",
		"cmd":             "command-v1",
		"cmdack":          "command-ack-v1",
		"config.desired":  "config-v1",
		"config.reported": "config-v1",
		"status":          "status-v1",
	}
)

// Topic is one canonical fleet/v1 MQTT topic.
type Topic struct {
	Raw      string
	Site     string
	DeviceID string
	Suffix   string
	Channel  string
}

// ParseTopic splits fleet/v1/{site}/{device_id}/{suffix}.
func ParseTopic(raw string) (Topic, error) {
	parts := strings.Split(raw, "/")
	if len(parts) < 5 || parts[0] != "fleet" || parts[1] != "v1" {
		return Topic{}, fmt.Errorf("unparsable topic %q", raw)
	}
	site, device := parts[2], parts[3]
	if !siteRE.MatchString(site) {
		return Topic{}, fmt.Errorf("site %q does not match %s", site, siteRE)
	}
	if !devRE.MatchString(device) {
		return Topic{}, fmt.Errorf("device_id %q does not match %s", device, devRE)
	}
	suffix := strings.Join(parts[4:], "/")
	channel, ok := channelBySuffix[suffix]
	if !ok {
		return Topic{}, fmt.Errorf("unknown suffix %q", suffix)
	}
	return Topic{Raw: raw, Site: site, DeviceID: device, Suffix: suffix, Channel: channel}, nil
}

// NATSSubject is fleet.v1.{channel}.{site}.{device_id}.
func (t Topic) NATSSubject() string {
	return "fleet.v1." + t.Channel + "." + t.Site + "." + t.DeviceID
}

// PubSubTopic is the G-1 topic name for this channel. Live publish stays behind the gate.
func (t Topic) PubSubTopic() (string, error) {
	switch t.Channel {
	case "telemetry":
		return "fleet-v1-telemetry", nil
	case "state":
		return "fleet-v1-state", nil
	case "status":
		return "fleet-v1-status", nil
	case "events":
		return "fleet-v1-events", nil
	case "cmdack":
		return "fleet-v1-cmdack", nil
	case "config.desired":
		return "fleet-v1-config-desired", nil
	case "config.reported":
		return "fleet-v1-config-reported", nil
	case "cmd":
		return "fleet-v1-cmd", nil
	default:
		return "", fmt.Errorf("no pubsub topic for %s", t.Channel)
	}
}

// Validator checks payloads against the JSON Schemas in dir.
type Validator struct {
	schemas map[string]*jsonschema.Schema
}

// NewValidator loads every *.json schema in dir. The file stem is the schema name.
func NewValidator(dir string) (*Validator, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat = true
	v := &Validator{schemas: map[string]*jsonschema.Schema{}}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := c.AddResource(path, bytes.NewReader(raw)); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		sch, err := c.Compile(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		name := strings.TrimSuffix(e.Name(), ".json")
		v.schemas[name] = sch
	}
	if len(v.schemas) == 0 {
		return nil, fmt.Errorf("no schemas in %s", dir)
	}
	return v, nil
}

// ValidateChannel checks payload against the schema for a fleet channel.
func (v *Validator) ValidateChannel(channel string, payload []byte) error {
	name, ok := schemaByChannel[channel]
	if !ok {
		return fmt.Errorf("no schema for channel %s", channel)
	}
	return v.Validate(name, payload)
}

// Validate checks payload against a named schema (telemetry-v1, envelope-v1, …).
func (v *Validator) Validate(name string, payload []byte) error {
	sch, ok := v.schemas[name]
	if !ok {
		return fmt.Errorf("schema %s not loaded", name)
	}
	if channelLimit(name, len(payload)) {
		return fmt.Errorf("%s payload %d bytes exceeds limit", name, len(payload))
	}
	var doc any
	if err := json.Unmarshal(payload, &doc); err != nil {
		return fmt.Errorf("json: %w", err)
	}
	if err := sch.Validate(doc); err != nil {
		return err
	}
	if name == "telemetry-v1" || name == "state-v1" {
		return checkTelemetryClass(doc)
	}
	return nil
}

func channelLimit(name string, n int) bool {
	switch name {
	case "telemetry-v1":
		return n > MaxTelemetrySize
	case "command-v1":
		return n > MaxCommandSize
	case "envelope-v1":
		return n > MaxEnvelopeSize
	default:
		return n > MaxEnvelopeSize
	}
}

func checkTelemetryClass(doc any) error {
	m, ok := doc.(map[string]any)
	if !ok {
		return fmt.Errorf("telemetry is not an object")
	}
	class, _ := m["robot_class"].(string)
	pos, exists := m["position"]
	posNull := exists && pos == nil
	temps, _ := m["motor_temp_c"].([]any)
	switch class {
	case "virtual":
		if !posNull {
			return fmt.Errorf("virtual telemetry requires position null")
		}
		if len(temps) != 0 {
			return fmt.Errorf("virtual telemetry requires motor_temp_c []")
		}
	case "sim":
		if posNull {
			return fmt.Errorf("sim telemetry requires a position object")
		}
	}
	return nil
}

// Envelope is the object ingest-bridge publishes to NATS and, at gate G-1, to Pub/Sub.
type Envelope struct {
	EnvelopeVersion string          `json:"envelope_version"`
	Source          string          `json:"source"`
	ReceivedAt      string          `json:"received_at"`
	MQTTTopic       string          `json:"mqtt_topic"`
	Site            string          `json:"site"`
	DeviceID        string          `json:"device_id"`
	Channel         string          `json:"channel"`
	Seq             uint64          `json:"seq"`
	Payload         json.RawMessage `json:"payload"`
	Trace           *Trace          `json:"trace,omitempty"`
}

// Trace carries W3C traceparent. It is not a metric label.
type Trace struct {
	Traceparent string `json:"traceparent"`
}

// BuildEnvelope wraps a validated payload. seqFromPayload wins over the MQTT user property.
func BuildEnvelope(source string, topic Topic, payload []byte, received time.Time, seqProp, traceparent string) (Envelope, error) {
	seq, ok := payloadSeq(payload)
	if !ok {
		var err error
		seq, err = parseSeq(seqProp)
		if err != nil {
			return Envelope{}, err
		}
	}
	env := Envelope{
		EnvelopeVersion: EnvelopeVersion,
		Source:          source,
		ReceivedAt:      received.UTC().Format(time.RFC3339Nano),
		MQTTTopic:       topic.Raw,
		Site:            topic.Site,
		DeviceID:        topic.DeviceID,
		Channel:         topic.Channel,
		Seq:             seq,
		Payload:         append(json.RawMessage(nil), payload...),
	}
	if traceparent != "" {
		env.Trace = &Trace{Traceparent: traceparent}
	}
	return env, nil
}

func payloadSeq(payload []byte) (uint64, bool) {
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return 0, false
	}
	switch v := m["seq"].(type) {
	case float64:
		if v < 0 {
			return 0, false
		}
		return uint64(v), true
	case json.Number:
		n, err := v.Int64()
		if err != nil || n < 0 {
			return 0, false
		}
		return uint64(n), true
	default:
		return 0, false
	}
}

func parseSeq(s string) (uint64, error) {
	if s == "" {
		return 0, nil
	}
	var n uint64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("seq %q is not an integer", s)
		}
		n = n*10 + uint64(c-'0')
	}
	return n, nil
}

// PayloadTime reads ts or issued_at. ok is false when neither is present.
func PayloadTime(payload []byte) (time.Time, bool) {
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return time.Time{}, false
	}
	for _, key := range []string{"ts", "issued_at"} {
		s, _ := m[key].(string)
		if s == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// AckKey is the cmd-ack dedupe key (command_id, status).
func AckKey(payload []byte) (string, bool) {
	var m struct {
		CommandID string `json:"command_id"`
		Status    string `json:"status"`
	}
	if err := json.Unmarshal(payload, &m); err != nil || m.CommandID == "" || m.Status == "" {
		return "", false
	}
	return m.CommandID + ":" + m.Status, true
}

// DedupeKey is (device_id, channel, seq, ts), or (command_id, status) for cmd-ack.
// ts is in the key because seq restarts at 1 when a device restarts; a redelivery carries the same ts.
func DedupeKey(topic Topic, seq uint64, payload []byte) string {
	if topic.Channel == "cmdack" {
		if k, ok := AckKey(payload); ok {
			return topic.DeviceID + ":cmdack:" + k
		}
	}
	if topic.Channel == "cmd" {
		var m struct {
			CommandID string `json:"command_id"`
		}
		if json.Unmarshal(payload, &m) == nil && m.CommandID != "" {
			return topic.DeviceID + ":cmd:" + m.CommandID
		}
	}
	if ts, ok := PayloadTime(payload); ok {
		return fmt.Sprintf("%s:%s:%d:%d", topic.DeviceID, topic.Channel, seq, ts.UnixNano())
	}
	return fmt.Sprintf("%s:%s:%d", topic.DeviceID, topic.Channel, seq)
}
