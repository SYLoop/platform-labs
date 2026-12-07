package fleetsim

import (
	"math/rand"
	"net"
	"time"
)

// Profile is an in-process link model. Numbers are lab defaults, not measured robot performance.
type Profile struct {
	Name         string
	LatencyMean  time.Duration
	Jitter       time.Duration
	Loss         float64
	CapBps       int
	DropoutMin   time.Duration
	DropoutMax   time.Duration
	DropoutEvery time.Duration
	BackoffMin   time.Duration
	BackoffMax   time.Duration
}

// Profiles are the five links from the design. CapBps 0 means unlimited.
func Profiles() map[string]Profile {
	return map[string]Profile{
		"lan-good": {
			Name: "lan-good", LatencyMean: 5 * time.Millisecond, Jitter: 2 * time.Millisecond,
		},
		"wifi-warehouse": {
			Name: "wifi-warehouse", LatencyMean: 40 * time.Millisecond, Jitter: 20 * time.Millisecond,
			Loss: 0.01, CapBps: 2_000_000,
			DropoutMin: 2 * time.Second, DropoutMax: 2 * time.Second, DropoutEvery: 5 * time.Minute,
			BackoffMin: time.Second, BackoffMax: 16 * time.Second,
		},
		"lte-marginal": {
			Name: "lte-marginal", LatencyMean: 120 * time.Millisecond, Jitter: 80 * time.Millisecond,
			Loss: 0.03, CapBps: 500_000,
			DropoutMin: 10 * time.Second, DropoutMax: 10 * time.Second, DropoutEvery: 3 * time.Minute,
			BackoffMin: time.Second, BackoffMax: 32 * time.Second,
		},
		"high-latency": {
			Name: "high-latency", LatencyMean: 600 * time.Millisecond, Jitter: 100 * time.Millisecond,
			Loss: 0.005, CapBps: 250_000,
			DropoutMin: 5 * time.Second, DropoutMax: 5 * time.Second, DropoutEvery: 30 * time.Minute,
			BackoffMin: 2 * time.Second, BackoffMax: 16 * time.Second,
		},
		"flaky-dropout": {
			Name: "flaky-dropout", LatencyMean: 80 * time.Millisecond, Jitter: 40 * time.Millisecond,
			Loss: 0.02, CapBps: 1_000_000,
			DropoutMin: 30 * time.Second, DropoutMax: 90 * time.Second, DropoutEvery: 2 * time.Minute,
			BackoffMin: time.Second, BackoffMax: 64 * time.Second,
		},
	}
}

// Conn wraps a net.Conn with latency, loss and a byte-rate cap.
// Loss drops the payload and reports a successful write so the caller sees a black hole, not a TCP reset.
type Conn struct {
	net.Conn
	Profile Profile
	rng     *rand.Rand
	sleep   func(time.Duration)
}

// Wrap returns a shim. sleep defaults to time.Sleep; tests pass a recorder.
func Wrap(inner net.Conn, p Profile, rng *rand.Rand, sleep func(time.Duration)) *Conn {
	if sleep == nil {
		sleep = time.Sleep
	}
	if rng == nil {
		rng = rand.New(rand.NewSource(1))
	}
	return &Conn{Conn: inner, Profile: p, rng: rng, sleep: sleep}
}

// Delay is the shim wait for n bytes, including the rate cap.
func (c *Conn) Delay(n int) time.Duration {
	lat := c.Profile.LatencyMean
	if c.Profile.Jitter > 0 {
		span := int64(c.Profile.Jitter)*2 + 1
		delta := time.Duration(c.rng.Int63n(span)) - c.Profile.Jitter
		lat += delta
	}
	if lat < 0 {
		lat = 0
	}
	if c.Profile.CapBps > 0 && n > 0 {
		secs := float64(n*8) / float64(c.Profile.CapBps)
		lat += time.Duration(secs * float64(time.Second))
	}
	return lat
}

// Drop reports whether this write is lost.
func (c *Conn) Drop() bool {
	return c.Profile.Loss > 0 && c.rng.Float64() < c.Profile.Loss
}

// Write delays, then either discards or forwards the bytes.
func (c *Conn) Write(p []byte) (int, error) {
	wait := c.Delay(len(p))
	drop := c.Drop()
	if wait > 0 {
		c.sleep(wait)
	}
	if drop {
		return len(p), nil
	}
	return c.Conn.Write(p)
}
