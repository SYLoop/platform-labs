package sim

import (
	"math"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Samples is a mutex-guarded sample set with exact quantiles.
type Samples struct {
	mu sync.Mutex
	v  []float64
}

func (s *Samples) Add(x float64) {
	s.mu.Lock()
	s.v = append(s.v, x)
	s.mu.Unlock()
}

func (s *Samples) Reset() {
	s.mu.Lock()
	s.v = nil
	s.mu.Unlock()
}

// Summary is a quantile summary (values in the unit they were added).
type Summary struct {
	N    int     `json:"n"`
	Min  float64 `json:"min"`
	P50  float64 `json:"p50"`
	P90  float64 `json:"p90"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	Max  float64 `json:"max"`
	Mean float64 `json:"mean"`
}

func (s *Samples) Summary() Summary {
	s.mu.Lock()
	v := append([]float64(nil), s.v...)
	s.mu.Unlock()
	return Summarize(v)
}

func Summarize(v []float64) Summary {
	if len(v) == 0 {
		return Summary{}
	}
	sort.Float64s(v)
	q := func(p float64) float64 {
		i := int(math.Ceil(p*float64(len(v)))) - 1
		if i < 0 {
			i = 0
		}
		return round(v[i])
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return Summary{N: len(v), Min: round(v[0]), P50: q(0.50), P90: q(0.90), P95: q(0.95), P99: q(0.99), Max: round(v[len(v)-1]),
		Mean: round(sum / float64(len(v)))}
}

func round(x float64) float64 { return math.Round(x*1000) / 1000 }

// Stats aggregates fleet-wide simulator counters.
type Stats struct {
	Connected       atomic.Int64
	ConnectsOK      atomic.Int64
	ConnectFailures sync.Map // reason -> *atomic.Int64
	CloseCodes      sync.Map // code -> *atomic.Int64
	DrainNotices    atomic.Int64
	Abnormal        atomic.Int64 // connection lost without a drain notice (and not frozen)
	HeartbeatsSent  atomic.Int64
	HeartbeatAcks   atomic.Int64
	TelemetrySent   atomic.Int64
	ToolCallsSent   atomic.Int64
	VerdictAllow    atomic.Int64
	VerdictDeny     atomic.Int64
	FindingKinds    sync.Map // kind -> *atomic.Int64
	Redactions      atomic.Int64

	ConnectMs    Samples // dial -> welcome
	HeartbeatMs  Samples // heartbeat RTT
	ReconnectMs  Samples // drain notice -> next welcome
	PolicyPushMs Samples // every pushed policy frame: pushed_at -> received (ms), all versions

	policyMu sync.Mutex
	policy   map[int]*Samples // version -> pushed_at -> received (ms)
	welcomeV map[int]int64    // policy version seen in welcome frames

	secretMu  sync.Mutex
	SecretIDs []string // tool calls that carried a seeded secret
	ShadowIDs []string // tool calls to non-allowlisted tools
	InjectIDs []string
}

func NewStats() *Stats { return &Stats{policy: map[int]*Samples{}, welcomeV: map[int]int64{}} }

func inc(m *sync.Map, k any) {
	v, _ := m.LoadOrStore(k, new(atomic.Int64))
	v.(*atomic.Int64).Add(1)
}

func snapshot(m *sync.Map) map[string]int64 {
	out := map[string]int64{}
	m.Range(func(k, v any) bool {
		out[toString(k)] = v.(*atomic.Int64).Load()
		return true
	})
	return out
}

func toString(k any) string {
	switch x := k.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	}
	return "?"
}

func (s *Stats) policyReceived(version int, latency time.Duration) {
	s.policyMu.Lock()
	ss := s.policy[version]
	if ss == nil {
		ss = &Samples{}
		s.policy[version] = ss
	}
	s.policyMu.Unlock()
	ms := float64(latency.Microseconds()) / 1000
	ss.Add(ms)
	s.PolicyPushMs.Add(ms)
}

func (s *Stats) welcomeVersion(v int) {
	s.policyMu.Lock()
	s.welcomeV[v]++
	s.policyMu.Unlock()
}

// PolicySummary returns delivery latency for one version.
func (s *Stats) PolicySummary(version int) Summary {
	s.policyMu.Lock()
	ss := s.policy[version]
	s.policyMu.Unlock()
	if ss == nil {
		return Summary{}
	}
	return ss.Summary()
}

// WelcomeVersions: policy versions agents were welcomed with.
func (s *Stats) WelcomeVersions() map[int]int64 {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	out := map[int]int64{}
	for k, v := range s.welcomeV {
		out[k] = v
	}
	return out
}

func (s *Stats) ResetWelcomeVersions() {
	s.policyMu.Lock()
	s.welcomeV = map[int]int64{}
	s.policyMu.Unlock()
}

func (s *Stats) addID(list *[]string, id string) {
	s.secretMu.Lock()
	if len(*list) < 50 {
		*list = append(*list, id)
	}
	s.secretMu.Unlock()
}

// Snapshot is a JSON-friendly view of the counters.
type Snapshot struct {
	Connected       int64            `json:"connected"`
	ConnectsOK      int64            `json:"connects_ok"`
	ConnectFailures map[string]int64 `json:"connect_failures"`
	CloseCodes      map[string]int64 `json:"close_codes"`
	DrainNotices    int64            `json:"drain_notices"`
	Abnormal        int64            `json:"abnormal_disconnects"`
	HeartbeatsSent  int64            `json:"heartbeats_sent"`
	HeartbeatAcks   int64            `json:"heartbeat_acks"`
	TelemetrySent   int64            `json:"telemetry_events_sent"`
	ToolCallsSent   int64            `json:"tool_calls_sent"`
	VerdictAllow    int64            `json:"verdict_allow"`
	VerdictDeny     int64            `json:"verdict_deny"`
	FindingKinds    map[string]int64 `json:"verdict_findings"`
	Redactions      int64            `json:"redactions"`
}

func (s *Stats) Snapshot() Snapshot {
	return Snapshot{Connected: s.Connected.Load(), ConnectsOK: s.ConnectsOK.Load(), ConnectFailures: snapshot(&s.ConnectFailures),
		CloseCodes: snapshot(&s.CloseCodes), DrainNotices: s.DrainNotices.Load(), Abnormal: s.Abnormal.Load(),
		HeartbeatsSent: s.HeartbeatsSent.Load(), HeartbeatAcks: s.HeartbeatAcks.Load(), TelemetrySent: s.TelemetrySent.Load(),
		ToolCallsSent: s.ToolCallsSent.Load(), VerdictAllow: s.VerdictAllow.Load(), VerdictDeny: s.VerdictDeny.Load(),
		FindingKinds: snapshot(&s.FindingKinds), Redactions: s.Redactions.Load()}
}
