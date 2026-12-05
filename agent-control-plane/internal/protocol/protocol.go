// Package protocol defines the agent <-> gateway wire protocol: JSON
// text frames over one WebSocket per agent. Every frame is an Envelope
// whose Type selects the payload.
//
// Agent -> gateway: hello, heartbeat, telemetry, policy_ack, tool_call.
// Gateway -> agent: welcome, heartbeat_ack, policy, tool_verdict, drain.
package protocol

import (
	"encoding/json"
	"time"
)

// Message types.
const (
	TypeHello        = "hello"
	TypeHeartbeat    = "heartbeat"
	TypeTelemetry    = "telemetry"
	TypePolicyAck    = "policy_ack"
	TypeToolCall     = "tool_call"
	TypeWelcome      = "welcome"
	TypeHeartbeatAck = "heartbeat_ack"
	TypePolicy       = "policy"
	TypeToolVerdict  = "tool_verdict"
	TypeDrain        = "drain"
)

// WebSocket close codes used by the gateway.
const (
	// CloseDrain: the gateway is draining (shutdown/deploy); reconnect
	// after the advertised delay, preferably to another gateway.
	CloseDrain = 4000
	// CloseHalfOpen: no frame or pong within the liveness window.
	CloseHalfOpen = 4001
	// CloseSlowConsumer: the agent did not drain its send queue.
	CloseSlowConsumer = 4002
	// CloseSuperseded: the same agent connected again elsewhere.
	CloseSuperseded = 4003
)

// Envelope is the frame wrapper.
type Envelope struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Encode marshals a typed payload into a frame.
func Encode(typ string, v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Envelope{Type: typ, Data: data})
}

type Hello struct {
	AgentVersion  string `json:"agent_version"`
	PolicyVersion int    `json:"policy_version"`
}

type Heartbeat struct {
	Seq      int64  `json:"seq"`
	SentAtNs int64  `json:"sent_at_ns"`
	Status   string `json:"status,omitempty"`
}

type HeartbeatAck struct {
	Seq      int64 `json:"seq"`
	SentAtNs int64 `json:"sent_at_ns"`
}

type TelemetryEvent struct {
	TS        time.Time       `json:"ts"`
	Seq       int64           `json:"seq"`
	Kind      string          `json:"kind"`
	CPUPct    float32         `json:"cpu_pct"`
	MemMB     int32           `json:"mem_mb"`
	ProcCount int32           `json:"proc_count"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type Telemetry struct {
	Events []TelemetryEvent `json:"events"`
}

type PolicyAck struct {
	Version int `json:"version"`
}

// ToolCall is an MCP-style tool invocation observed on the endpoint.
type ToolCall struct {
	ID          string          `json:"id"`
	Server      string          `json:"server"`
	Tool        string          `json:"tool"`
	Description string          `json:"description,omitempty"`
	Arguments   json.RawMessage `json:"arguments,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
	DurationMs  int             `json:"duration_ms"`
}

// Finding is the gateway's governance verdict detail.
type Finding struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
}

type ToolVerdict struct {
	ID         string    `json:"id"`
	Decision   string    `json:"decision"` // allow | deny
	Redactions int       `json:"redactions"`
	Findings   []Finding `json:"findings,omitempty"`
}

// PolicyDoc is the effective policy delivered to an agent.
type PolicyDoc struct {
	Version  int             `json:"version"`
	Group    string          `json:"group"`
	Body     json.RawMessage `json:"body"`
	Mode     string          `json:"governance_mode"`
	Allow    []string        `json:"tool_allowlist"`
	PushedAt time.Time       `json:"pushed_at"`
}

type Welcome struct {
	AgentID           string    `json:"agent_id"`
	GatewayID         string    `json:"gateway_id"`
	HeartbeatInterval int       `json:"heartbeat_interval_s"`
	Policy            PolicyDoc `json:"policy"`
}

type Drain struct {
	Reason           string `json:"reason"`
	ReconnectAfterMs int    `json:"reconnect_after_ms"`
}
