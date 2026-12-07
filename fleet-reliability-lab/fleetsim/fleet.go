package fleetsim

import (
	"fmt"
	"math/rand"
	"time"
)

// Scenario is the fleetsim input. Seed plus the shard index selects device subseeds.
type Scenario struct {
	Seed     int64
	Site     string
	Devices  int
	Profile  string
	Shard    string
	OTAFail  float64
	Duration time.Duration
}

// Fleet is one process of virtual devices. Shard "i/N" keeps devices whose index % N == i.
type Fleet struct {
	Devices []*Device
}

// NewFleet builds the devices for a scenario. Count must be 1..200.
func NewFleet(sc Scenario) (*Fleet, error) {
	if sc.Devices < 1 || sc.Devices > 200 {
		return nil, fmt.Errorf("devices %d outside 1..200", sc.Devices)
	}
	if sc.Site == "" {
		sc.Site = "lab"
	}
	profiles := Profiles()
	p, ok := profiles[sc.Profile]
	if !ok {
		if sc.Profile == "" {
			p = profiles["lan-good"]
		} else {
			return nil, fmt.Errorf("unknown profile %s", sc.Profile)
		}
	}
	shardI, shardN := 0, 1
	if sc.Shard != "" {
		if _, err := fmt.Sscanf(sc.Shard, "%d/%d", &shardI, &shardN); err != nil || shardN < 1 || shardI < 0 || shardI >= shardN {
			return nil, fmt.Errorf("shard %q", sc.Shard)
		}
	}
	f := &Fleet{}
	for i := 1; i <= sc.Devices; i++ {
		if (i-1)%shardN != shardI {
			continue
		}
		id := fmt.Sprintf("vdev-%03d", i)
		dev := NewDevice(sc.Site, id, sc.Seed+int64(i), p)
		dev.OTAFail = sc.OTAFail
		dev.rng = rand.New(rand.NewSource(sc.Seed + int64(i)*997))
		f.Devices = append(f.Devices, dev)
	}
	if len(f.Devices) == 0 {
		return nil, fmt.Errorf("shard %s selected no devices", sc.Shard)
	}
	return f, nil
}

// Run ticks every device for the duration and returns every publish.
func (f *Fleet) Run(duration time.Duration, start time.Time) []Out {
	var all []Out
	steps := int(duration / Tick)
	if steps < 1 {
		steps = 1
	}
	for s := 0; s < steps; s++ {
		wall := start.Add(time.Duration(s+1) * Tick)
		for _, d := range f.Devices {
			all = append(all, d.Advance(Tick, wall)...)
		}
	}
	return all
}

// KillFraction marks the first fraction of devices offline and returns their status publishes.
func (f *Fleet) KillFraction(frac float64, wall time.Time) []Out {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	n := int(float64(len(f.Devices))*frac + 0.5)
	var out []Out
	for i := 0; i < n && i < len(f.Devices); i++ {
		out = append(out, f.Devices[i].Kill(wall))
	}
	return out
}
