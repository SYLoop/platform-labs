// Package registry holds the device use cases: register, get, list, update
// state, decommission. The interfaces below belong to this package (the
// consumer); the implementations live in their own packages and are bound in
// the composition root.
package registry

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/SYProds/platform-labs/device-registry/internal/telemetry"
	"github.com/google/wire"
	"go.opentelemetry.io/otel/trace"
)

type Store interface {
	Insert(ctx context.Context, d device.Device) error
	Get(ctx context.Context, fleet, id string) (device.Device, error)
	List(ctx context.Context, fleet string, status device.Status) ([]device.Device, error)
	Update(ctx context.Context, d device.Device) (device.Device, error)
}

type Cache interface {
	Get(ctx context.Context, key string) (device.Device, bool, error)
	Set(ctx context.Context, key string, d device.Device) error
	Delete(ctx context.Context, key string) error
}

type Publisher interface {
	Publish(ctx context.Context, e device.Event) error
}

// Service is the registry. Writes go store -> cache invalidation -> event.
// Reads go cache -> store -> cache fill. A failed invalidation or publish is
// logged and counted; the write itself has already committed.
type Service struct {
	store   Store
	cache   Cache
	pub     Publisher
	metrics *telemetry.Metrics
	tracer  trace.Tracer
	log     *slog.Logger
}

var ProviderSet = wire.NewSet(NewService)

func NewService(store Store, cache Cache, pub Publisher, m *telemetry.Metrics, tr trace.Tracer, log *slog.Logger) *Service {
	return &Service{store: store, cache: cache, pub: pub, metrics: m, tracer: tr, log: log}
}

func (s *Service) Register(ctx context.Context, fleet string, in device.NewDevice) (device.Device, error) {
	if err := in.Validate(); err != nil {
		return device.Device{}, err
	}
	now := time.Now().UTC()
	d := device.Device{
		ID: in.ID, FleetID: fleet, Name: in.Name, Kind: in.Kind,
		State:     device.State{Status: device.StatusActive},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.storeCall(ctx, "store.insert", func(ctx context.Context) error {
		return s.store.Insert(ctx, d)
	}); err != nil {
		return device.Device{}, err
	}
	s.invalidate(ctx, fleet, d.ID)
	s.publish(ctx, device.EventRegistered, d)
	return d, nil
}

// Get is read-through: a cache hit is served without touching the store.
func (s *Service) Get(ctx context.Context, fleet, id string) (device.Device, error) {
	key := cacheKey(fleet, id)
	if d, ok := s.cacheGet(ctx, key); ok {
		s.metrics.CacheHits.Inc()
		return d, nil
	}
	s.metrics.CacheMisses.Inc()
	d, err := s.storeGet(ctx, fleet, id)
	if err != nil {
		return device.Device{}, err
	}
	s.cacheSet(ctx, key, d)
	return d, nil
}

// List reads from the store and is not cached.
// shortcut: list is not cached and not paginated, add a cursor and a list cache once a fleet outgrows the store cap.
func (s *Service) List(ctx context.Context, fleet string, status device.Status) ([]device.Device, error) {
	if status != "" && !status.Valid() {
		return nil, fmt.Errorf("%w: unknown status %q", device.ErrInvalid, status)
	}
	var out []device.Device
	err := s.storeCall(ctx, "store.list", func(ctx context.Context) error {
		var err error
		out, err = s.store.List(ctx, fleet, status)
		return err
	})
	return out, err
}

func (s *Service) UpdateState(ctx context.Context, fleet, id string, st device.State) (device.Device, error) {
	if err := st.Validate(); err != nil {
		return device.Device{}, err
	}
	d, err := s.storeGet(ctx, fleet, id)
	if err != nil {
		return device.Device{}, err
	}
	if d.State.Status == device.StatusDecommissioned {
		return device.Device{}, fmt.Errorf("%w: device is decommissioned", device.ErrConflict)
	}
	d.State = st
	return s.save(ctx, d, device.EventStateChanged)
}

// Decommission is idempotent: a second call returns the device without a new event.
func (s *Service) Decommission(ctx context.Context, fleet, id string) (device.Device, error) {
	d, err := s.storeGet(ctx, fleet, id)
	if err != nil {
		return device.Device{}, err
	}
	if d.State.Status == device.StatusDecommissioned {
		return d, nil
	}
	d.State.Status = device.StatusDecommissioned
	return s.save(ctx, d, device.EventDecommissioned)
}

func (s *Service) save(ctx context.Context, d device.Device, t device.EventType) (device.Device, error) {
	d.UpdatedAt = time.Now().UTC()
	var updated device.Device
	if err := s.storeCall(ctx, "store.update", func(ctx context.Context) error {
		var err error
		updated, err = s.store.Update(ctx, d)
		return err
	}); err != nil {
		return device.Device{}, err
	}
	s.invalidate(ctx, updated.FleetID, updated.ID)
	s.publish(ctx, t, updated)
	return updated, nil
}

func (s *Service) storeGet(ctx context.Context, fleet, id string) (device.Device, error) {
	var d device.Device
	err := s.storeCall(ctx, "store.get", func(ctx context.Context) error {
		var err error
		d, err = s.store.Get(ctx, fleet, id)
		return err
	})
	return d, err
}

// storeCall wraps a store operation in a span. Expected errors such as not-found are not recorded as span errors.
func (s *Service) storeCall(ctx context.Context, name string, fn func(context.Context) error) error {
	ctx, span := s.tracer.Start(ctx, name)
	defer span.End()
	return fn(ctx)
}

func (s *Service) cacheGet(ctx context.Context, key string) (device.Device, bool) {
	ctx, span := s.tracer.Start(ctx, "cache.get")
	defer span.End()
	d, ok, err := s.cache.Get(ctx, key)
	if err != nil {
		// A cache outage degrades to store reads instead of failing the request.
		s.log.WarnContext(ctx, "cache read failed, reading store", "err", err, "key", key)
		return device.Device{}, false
	}
	return d, ok
}

func (s *Service) cacheSet(ctx context.Context, key string, d device.Device) {
	ctx, span := s.tracer.Start(ctx, "cache.set")
	defer span.End()
	if err := s.cache.Set(ctx, key, d); err != nil {
		s.log.WarnContext(ctx, "cache fill failed", "err", err, "key", key)
	}
}

func (s *Service) invalidate(ctx context.Context, fleet, id string) {
	ctx, span := s.tracer.Start(ctx, "cache.delete")
	defer span.End()
	if err := s.cache.Delete(ctx, cacheKey(fleet, id)); err != nil {
		s.metrics.CacheInvalidationFailures.Inc()
		s.log.ErrorContext(ctx, "cache invalidation failed, reads may be stale until cache TTL", "err", err, "device_id", id)
	}
}

func (s *Service) publish(ctx context.Context, t device.EventType, d device.Device) {
	ctx, span := s.tracer.Start(ctx, "events.publish")
	defer span.End()
	e := device.Event{Type: t, Device: d, At: time.Now().UTC(), TraceParent: traceParent(span.SpanContext())}
	if err := s.pub.Publish(ctx, e); err != nil {
		s.metrics.PublishFailures.Inc()
		s.log.ErrorContext(ctx, "event publish failed, write already committed", "err", err, "event", t, "device_id", d.ID)
	}
}

func cacheKey(fleet, id string) string {
	return "device:" + fleet + ":" + id
}

func traceParent(sc trace.SpanContext) string {
	if !sc.IsValid() {
		return ""
	}
	return fmt.Sprintf("00-%s-%s-%02x", sc.TraceID(), sc.SpanID(), byte(sc.TraceFlags()))
}
