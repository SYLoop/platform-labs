package registry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/SYProds/platform-labs/device-registry/internal/telemetry"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.opentelemetry.io/otel/trace/noop"
)

// Fakes only: these tests never touch a database, Redis or NATS.

type fakeStore struct {
	mu   sync.Mutex
	rows map[string]device.Device
	gets int
}

func key(fleet, id string) string { return fleet + "/" + id }

func (f *fakeStore) Insert(_ context.Context, d device.Device) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rows[key(d.FleetID, d.ID)]; ok {
		return device.ErrConflict
	}
	f.rows[key(d.FleetID, d.ID)] = d
	return nil
}

func (f *fakeStore) Get(_ context.Context, fleet, id string) (device.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	d, ok := f.rows[key(fleet, id)]
	if !ok {
		return device.Device{}, device.ErrNotFound
	}
	return d, nil
}

func (f *fakeStore) List(_ context.Context, fleet string, status device.Status) ([]device.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []device.Device
	for _, d := range f.rows {
		if d.FleetID == fleet && (status == "" || d.State.Status == status) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (f *fakeStore) Update(_ context.Context, d device.Device) (device.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rows[key(d.FleetID, d.ID)]; !ok {
		return device.Device{}, device.ErrNotFound
	}
	f.rows[key(d.FleetID, d.ID)] = d
	return d, nil
}

type fakeCache struct {
	mu        sync.Mutex
	items     map[string]device.Device
	getErr    error
	deleteErr error
}

func (c *fakeCache) Get(_ context.Context, k string) (device.Device, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.getErr != nil {
		return device.Device{}, false, c.getErr
	}
	d, ok := c.items[k]
	return d, ok, nil
}

func (c *fakeCache) Set(_ context.Context, k string, d device.Device) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[k] = d
	return nil
}

func (c *fakeCache) Delete(_ context.Context, k string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, k)
	return c.deleteErr
}

type fakePublisher struct {
	mu     sync.Mutex
	events []device.Event
	err    error
}

func (p *fakePublisher) Publish(_ context.Context, e device.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	p.events = append(p.events, e)
	return nil
}

type rig struct {
	svc     *Service
	store   *fakeStore
	cache   *fakeCache
	pub     *fakePublisher
	metrics *telemetry.Metrics
}

func newRig(t *testing.T) rig {
	t.Helper()
	r := rig{
		store:   &fakeStore{rows: map[string]device.Device{}},
		cache:   &fakeCache{items: map[string]device.Device{}},
		pub:     &fakePublisher{},
		metrics: telemetry.NewMetrics(),
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r.svc = NewService(r.store, r.cache, r.pub, r.metrics, noop.NewTracerProvider().Tracer("test"), log)
	return r
}

func register(t *testing.T, s *Service, id string) device.Device {
	t.Helper()
	d, err := s.Register(context.Background(), "fleet-a", device.NewDevice{ID: id, Name: "amr", Kind: "amr"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return d
}

func TestReadThroughCacheAndInvalidation(t *testing.T) {
	r := newRig(t)
	register(t, r.svc, "dev-1")

	if _, err := r.svc.Get(context.Background(), "fleet-a", "dev-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Get(context.Background(), "fleet-a", "dev-1"); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(r.metrics.CacheHits); got != 1 {
		t.Fatalf("cache hits = %v, want 1 (second read served from cache)", got)
	}
	if r.store.gets != 1 {
		t.Fatalf("store reads = %d, want 1", r.store.gets)
	}

	st := device.State{Status: device.StatusActive, Battery: 42}
	if _, err := r.svc.UpdateState(context.Background(), "fleet-a", "dev-1", st); err != nil {
		t.Fatal(err)
	}
	got, err := r.svc.Get(context.Background(), "fleet-a", "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.State.Battery != 42 {
		t.Fatalf("read after write returned battery %d, want 42 (stale cache)", got.State.Battery)
	}
}

func TestCacheReadErrorFallsBackToStore(t *testing.T) {
	r := newRig(t)
	register(t, r.svc, "dev-1")
	r.cache.getErr = errors.New("redis down")

	if _, err := r.svc.Get(context.Background(), "fleet-a", "dev-1"); err != nil {
		t.Fatalf("get with cache down: %v", err)
	}
	if got := testutil.ToFloat64(r.metrics.CacheMisses); got != 1 {
		t.Fatalf("cache misses = %v, want 1", got)
	}
}

func TestPublishFailureDoesNotFailCommittedWrite(t *testing.T) {
	r := newRig(t)
	r.pub.err = errors.New("nats down")

	register(t, r.svc, "dev-1")

	if got := testutil.ToFloat64(r.metrics.PublishFailures); got != 1 {
		t.Fatalf("publish failures = %v, want 1", got)
	}
	if _, ok := r.store.rows[key("fleet-a", "dev-1")]; !ok {
		t.Fatal("write was not persisted")
	}
}

func TestInvalidationFailureKeepsWriteAndCountsError(t *testing.T) {
	r := newRig(t)
	register(t, r.svc, "dev-1")
	r.cache.deleteErr = errors.New("redis timeout")

	d, err := r.svc.UpdateState(context.Background(), "fleet-a", "dev-1", device.State{Status: device.StatusActive, Battery: 7})
	if err != nil {
		t.Fatalf("write must succeed when only invalidation fails: %v", err)
	}
	if d.State.Battery != 7 {
		t.Fatalf("returned battery %d, want 7", d.State.Battery)
	}
	if got := testutil.ToFloat64(r.metrics.CacheInvalidationFailures); got != 1 {
		t.Fatalf("invalidation failures = %v, want 1", got)
	}
}

func TestDecommissionIsTerminalAndIdempotent(t *testing.T) {
	r := newRig(t)
	register(t, r.svc, "dev-1")
	ctx := context.Background()

	if _, err := r.svc.Decommission(ctx, "fleet-a", "dev-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Decommission(ctx, "fleet-a", "dev-1"); err != nil {
		t.Fatal(err)
	}
	_, err := r.svc.UpdateState(ctx, "fleet-a", "dev-1", device.State{Status: device.StatusActive})
	if !errors.Is(err, device.ErrConflict) {
		t.Fatalf("update after decommission: err = %v, want ErrConflict", err)
	}

	want := []device.EventType{device.EventRegistered, device.EventDecommissioned}
	if len(r.pub.events) != len(want) {
		t.Fatalf("events = %d, want %d (second decommission must not publish)", len(r.pub.events), len(want))
	}
	for i, e := range r.pub.events {
		if e.Type != want[i] {
			t.Fatalf("event %d = %s, want %s", i, e.Type, want[i])
		}
	}
}

func TestInvalidInputIsRejectedBeforeStore(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()

	if _, err := r.svc.Register(ctx, "fleet-a", device.NewDevice{ID: "Bad_ID", Name: "x", Kind: "x"}); !errors.Is(err, device.ErrInvalid) {
		t.Fatalf("bad id: err = %v, want ErrInvalid", err)
	}
	register(t, r.svc, "dev-1")
	if _, err := r.svc.UpdateState(ctx, "fleet-a", "dev-1", device.State{Status: device.StatusActive, Battery: 101}); !errors.Is(err, device.ErrInvalid) {
		t.Fatalf("battery 101: err = %v, want ErrInvalid", err)
	}
	if _, err := r.svc.List(ctx, "fleet-a", "bogus"); !errors.Is(err, device.ErrInvalid) {
		t.Fatalf("bogus status filter: err = %v, want ErrInvalid", err)
	}
}
