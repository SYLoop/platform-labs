package fleetsim

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"time"
)

// State is the virtual-device lifecycle. Physics below is a lab model, not robot performance.
type State string

const (
	StateBooting    State = "booting"
	StateIdle       State = "idle"
	StateNavigating State = "navigating"
	StateCharging   State = "charging"
	StateFaulted    State = "faulted"
	StateOffline    State = "offline"
	StateUpdating   State = "updating"
)

// Defaults are physics-lite knobs. They are not measurements of a robot.
const (
	DefaultPowerNavW  = 40.0
	DefaultPowerIdleW = 8.0
	DefaultPowerChgW  = -60.0
	DefaultCapacityWh = 240.0
	DefaultSpeedMPS   = 1.4
	Tick              = 100 * time.Millisecond
	TelemetryEvery    = time.Second
	StateEvery        = 30 * time.Second
	CommandLRU        = 1024
)

// Out is one MQTT publish a device wants to send.
type Out struct {
	Topic    string
	QoS      byte
	Retain   bool
	Payload  []byte
	Seq      uint32
	Channel  string
	User     map[string]string
	Critical bool
}

// Command is a command-v1 the device may execute.
type Command struct {
	CommandID   string
	Type        string
	Params      map[string]any
	IssuedAt    time.Time
	TTL         time.Duration
	Traceparent string
}

// Device is one virtual MQTT client. One goroutine owns it.
type Device struct {
	ID            string
	Site          string
	Class         string
	State         State
	Seq           uint32
	BatteryPct    float64
	Voltage       float64
	MotorTemp     []float64
	Uptime        time.Duration
	Logical       time.Duration
	FW            string
	ConfigVersion int64
	X, Y, Heading float64
	Profile       Profile
	rng           *rand.Rand
	lastTelem     time.Duration
	lastState     time.Duration
	seen          map[string]string
	seenOrder     []string
	killed        bool
	offlineUntil  time.Duration
	nextDropout   time.Duration
	ClockOffset   time.Duration
	PowerNavW     float64
	PowerIdleW    float64
	PowerChgW     float64
	CapacityWh    float64
	SpeedMPS      float64
	OTAFail       float64
	reconnects    []time.Duration
}

// NewDevice builds a virtual device. seed selects its RNG stream.
func NewDevice(site, id string, seed int64, profile Profile) *Device {
	return &Device{
		ID:         id,
		Site:       site,
		Class:      "virtual",
		State:      StateBooting,
		BatteryPct: 90,
		Voltage:    24.1,
		FW:         "v0.4.1",
		Profile:    profile,
		rng:        rand.New(rand.NewSource(seed)),
		seen:       map[string]string{},
		PowerNavW:  DefaultPowerNavW,
		PowerIdleW: DefaultPowerIdleW,
		PowerChgW:  DefaultPowerChgW,
		CapacityWh: DefaultCapacityWh,
		SpeedMPS:   DefaultSpeedMPS,
	}
}

// Advance moves the device by dt of logical time and returns due publishes.
// wall is the timestamp written into payloads, plus ClockOffset.
func (d *Device) Advance(dt time.Duration, wall time.Time) []Out {
	if d.killed {
		return nil
	}
	d.Logical += dt
	d.Uptime += dt
	var out []Out
	if d.State == StateOffline {
		if d.Logical < d.offlineUntil {
			return nil
		}
		d.State = StateIdle
		d.reconnects = append(d.reconnects, d.offlineUntil)
		out = append(out, d.status("online", "", wall))
	}
	if d.State == StateBooting {
		d.State = StateIdle
		out = append(out, d.status("online", "", wall))
	}
	d.maybeDropout()
	if d.State == StateOffline {
		return out
	}
	d.physics(dt)
	if d.Logical-d.lastTelem >= TelemetryEvery {
		d.lastTelem = d.Logical
		out = append(out, d.telemetry(wall))
	}
	if d.Logical-d.lastState >= StateEvery {
		d.lastState = d.Logical
		out = append(out, d.stateMsg(wall))
	}
	return out
}

func (d *Device) maybeDropout() {
	if d.Profile.DropoutEvery <= 0 || d.State == StateOffline {
		return
	}
	if d.nextDropout == 0 {
		d.nextDropout = d.Profile.DropoutEvery
	}
	if d.Logical < d.nextDropout {
		return
	}
	span := d.Profile.DropoutMax - d.Profile.DropoutMin
	drop := d.Profile.DropoutMin
	if span > 0 {
		drop += time.Duration(d.rng.Int63n(int64(span) + 1))
	}
	d.State = StateOffline
	d.offlineUntil = d.Logical + drop
	d.nextDropout = d.offlineUntil + d.Profile.DropoutEvery
}

func (d *Device) physics(dt time.Duration) {
	hours := dt.Hours()
	p := d.PowerIdleW
	switch d.State {
	case StateNavigating:
		p = d.PowerNavW
		d.X += d.SpeedMPS * dt.Seconds()
		d.Heading = 90
	case StateCharging:
		p = d.PowerChgW
	}
	if d.CapacityWh > 0 {
		d.BatteryPct -= (p * hours) / d.CapacityWh * 100
	}
	if d.BatteryPct < 0 {
		d.BatteryPct = 0
	}
	if d.BatteryPct > 100 {
		d.BatteryPct = 100
	}
	if d.Class == "sim" {
		if len(d.MotorTemp) == 0 {
			d.MotorTemp = []float64{30}
		}
		target := 30.0
		if d.State == StateNavigating {
			target = 45
		}
		const tau = 30.0
		step := dt.Seconds() / tau
		if step > 1 {
			step = 1
		}
		for i := range d.MotorTemp {
			d.MotorTemp[i] += (target - d.MotorTemp[i]) * step
		}
	}
	if d.BatteryPct < 15 && d.State != StateCharging && d.State != StateFaulted && d.State != StateUpdating {
		d.State = StateCharging
	}
	if d.State == StateCharging && d.BatteryPct >= 95 {
		d.State = StateIdle
	}
}

// Kill takes the device offline until Resume. Used by FI-01.
func (d *Device) Kill(wall time.Time) Out {
	d.killed = true
	d.State = StateOffline
	return d.status("offline", "graceful", wall)
}

// Resume clears a kill.
func (d *Device) Resume(wall time.Time) Out {
	d.killed = false
	d.State = StateIdle
	return d.status("online", "", wall)
}

// HandleCommand validates command-v1 behaviour and returns acks.
// A repeated command_id returns the stored terminal status and does not run again.
func (d *Device) HandleCommand(cmd Command, wall time.Time) []Out {
	if prev, ok := d.seen[cmd.CommandID]; ok {
		return []Out{d.ack(cmd.CommandID, prev, "duplicate", wall)}
	}
	if cmd.TTL > 0 && wall.After(cmd.IssuedAt.Add(cmd.TTL)) {
		d.remember(cmd.CommandID, "expired")
		return []Out{d.ack(cmd.CommandID, "expired", "ttl", wall)}
	}
	var terminal string
	switch cmd.Type {
	case "pause":
		if d.State == StateNavigating {
			d.State = StateIdle
		}
		terminal = "completed"
	case "resume":
		if d.State == StateIdle || d.State == StateCharging {
			d.State = StateNavigating
		}
		terminal = "completed"
	case "reroute":
		if x, ok := num(cmd.Params["x"]); ok {
			d.X = x
		}
		if y, ok := num(cmd.Params["y"]); ok {
			d.Y = y
		}
		d.State = StateNavigating
		terminal = "completed"
	case "reboot":
		d.State = StateBooting
		terminal = "completed"
	case "config_push":
		d.ConfigVersion++
		terminal = "completed"
	case "ota_stage":
		d.State = StateUpdating
		if d.OTAFail > 0 && d.rng.Float64() < d.OTAFail {
			d.State = StateIdle
			d.remember(cmd.CommandID, "failed")
			return []Out{
				d.ack(cmd.CommandID, "received", "", wall),
				d.ack(cmd.CommandID, "accepted", "", wall),
				d.ack(cmd.CommandID, "failed", "rollback", wall),
			}
		}
		d.State = StateIdle
		terminal = "completed"
	default:
		d.remember(cmd.CommandID, "rejected")
		return []Out{d.ack(cmd.CommandID, "rejected", "unknown type", wall)}
	}
	d.remember(cmd.CommandID, terminal)
	return []Out{
		d.ack(cmd.CommandID, "received", "", wall),
		d.ack(cmd.CommandID, "accepted", "", wall),
		d.ack(cmd.CommandID, terminal, "", wall),
	}
}

func (d *Device) remember(id, status string) {
	if _, ok := d.seen[id]; ok {
		return
	}
	d.seen[id] = status
	d.seenOrder = append(d.seenOrder, id)
	for len(d.seenOrder) > CommandLRU {
		old := d.seenOrder[0]
		d.seenOrder = d.seenOrder[1:]
		delete(d.seen, old)
	}
}

func num(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func (d *Device) stamp(wall time.Time) string {
	return wall.Add(d.ClockOffset).UTC().Format(time.RFC3339Nano)
}

func (d *Device) nextSeq() uint32 {
	d.Seq++
	return d.Seq
}

func (d *Device) base() map[string]any {
	var pos any
	temps := []float64{}
	if d.Class == "sim" {
		pos = map[string]any{"x": d.X, "y": d.Y, "heading": d.Heading}
		temps = d.MotorTemp
		if temps == nil {
			temps = []float64{}
		}
	}
	return map[string]any{
		"schema_version": 1,
		"device_id":      d.ID,
		"robot_class":    d.Class,
		"uptime_ms":      d.Uptime.Milliseconds(),
		"position":       pos,
		"battery":        map[string]any{"pct": round1(d.BatteryPct), "voltage": d.Voltage},
		"motor_temp_c":   temps,
		"error_flags":    []string{},
		"link":           map[string]any{"rssi": -63, "latency_ms_hint": int(d.Profile.LatencyMean.Milliseconds())},
		"fw_version":     d.FW,
	}
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

func (d *Device) telemetry(wall time.Time) Out {
	seq := d.nextSeq()
	body := d.base()
	body["seq"] = seq
	body["ts"] = d.stamp(wall)
	return d.pub("telemetry", 0, false, body, seq)
}

func (d *Device) stateMsg(wall time.Time) Out {
	seq := d.nextSeq()
	body := d.base()
	body["seq"] = seq
	body["ts"] = d.stamp(wall)
	body["config_version"] = d.ConfigVersion
	body["last_seq"] = seq
	return d.pub("state", 1, true, body, seq)
}

func (d *Device) status(state, reason string, wall time.Time) Out {
	seq := d.nextSeq()
	body := map[string]any{
		"schema_version": 1,
		"device_id":      d.ID,
		"state":          state,
		"ts":             d.stamp(wall),
	}
	if reason != "" {
		body["reason"] = reason
	}
	return d.pub("status", 1, true, body, seq)
}

func (d *Device) ack(id, status, reason string, wall time.Time) Out {
	seq := d.nextSeq()
	body := map[string]any{
		"schema_version": 1,
		"command_id":     id,
		"status":         status,
		"ts":             d.stamp(wall),
	}
	if reason != "" {
		body["reason"] = reason
	}
	return d.pub("cmd-ack", 1, false, body, seq)
}

func (d *Device) pub(suffix string, qos byte, retain bool, body map[string]any, seq uint32) Out {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return Out{
		Topic:   fmt.Sprintf("fleet/v1/%s/%s/%s", d.Site, d.ID, suffix),
		QoS:     qos,
		Retain:  retain,
		Payload: raw,
		Seq:     seq,
		Channel: suffix,
		User:    map[string]string{"seq": fmt.Sprintf("%d", seq)},
	}
}

// Backoff is the exponential reconnect delay for attempt n (0-based), clamped to the profile.
func (d *Device) Backoff(attempt int) time.Duration {
	if d.Profile.BackoffMin <= 0 {
		return 0
	}
	dely := d.Profile.BackoffMin
	for i := 0; i < attempt; i++ {
		dely *= 2
		if dely >= d.Profile.BackoffMax {
			return d.Profile.BackoffMax
		}
	}
	if dely > d.Profile.BackoffMax && d.Profile.BackoffMax > 0 {
		return d.Profile.BackoffMax
	}
	return dely
}
