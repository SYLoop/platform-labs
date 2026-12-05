package ingest

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

type fakeWriter struct {
	tel, tool atomic.Int64
	batches   atomic.Int64
	delay     time.Duration
	mu        sync.Mutex
	perTenant map[uuid.UUID]int
	fail      atomic.Int64 // fail this many calls first
}

func (f *fakeWriter) InsertTelemetry(ctx context.Context, t uuid.UUID, rows []store.TelemetryRow) error {
	if f.fail.Load() > 0 {
		f.fail.Add(-1)
		return errors.New("transient")
	}
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	f.tel.Add(int64(len(rows)))
	f.batches.Add(1)
	f.mu.Lock()
	if f.perTenant == nil {
		f.perTenant = map[uuid.UUID]int{}
	}
	f.perTenant[t] += len(rows)
	f.mu.Unlock()
	return nil
}

func (f *fakeWriter) InsertToolCalls(ctx context.Context, t uuid.UUID, recs []store.ToolCallRecord) error {
	f.tool.Add(int64(len(recs)))
	f.batches.Add(1)
	return nil
}

func row() *store.TelemetryRow {
	return &store.TelemetryRow{AgentID: uuid.New(), TS: time.Now(), Kind: "metrics"}
}

func TestCloseFlushesEverything(t *testing.T) {
	w := &fakeWriter{}
	p := New(Config{Workers: 4, BatchSize: 100, FlushEvery: time.Hour}, w, nil)
	tenants := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	for i := 0; i < 10000; i++ {
		if err := p.Enqueue(context.Background(), Item{Tenant: tenants[i%3], Telemetry: row()}); err != nil {
			t.Fatal(err)
		}
	}
	p.Enqueue(context.Background(), Item{Tenant: tenants[0], ToolCall: &store.ToolCallRecord{ID: uuid.New()}})
	p.Close()
	if w.tel.Load() != 10000 || w.tool.Load() != 1 {
		t.Fatalf("flushed %d telemetry, %d tool calls", w.tel.Load(), w.tool.Load())
	}
	for _, tn := range tenants {
		if w.perTenant[tn] < 3333 {
			t.Fatalf("tenant %s got %d", tn, w.perTenant[tn])
		}
	}
	if err := p.Enqueue(context.Background(), Item{Tenant: tenants[0], Telemetry: row()}); !errors.Is(err, ErrClosed) {
		t.Fatalf("enqueue after close: %v", err)
	}
}

func TestBatchesBySizeAndTime(t *testing.T) {
	w := &fakeWriter{}
	p := New(Config{Workers: 1, BatchSize: 50, FlushEvery: 20 * time.Millisecond}, w, nil)
	tn := uuid.New()
	for i := 0; i < 120; i++ {
		p.Enqueue(context.Background(), Item{Tenant: tn, Telemetry: row()})
	}
	time.Sleep(100 * time.Millisecond) // the 20-row remainder flushes on the timer
	if w.tel.Load() != 120 || w.batches.Load() != 3 {
		t.Fatalf("rows %d batches %d, want 120 in 3", w.tel.Load(), w.batches.Load())
	}
	p.Close()
}

func TestBackpressureHonorsContext(t *testing.T) {
	w := &fakeWriter{delay: 200 * time.Millisecond}
	p := New(Config{Workers: 1, QueueSize: 2, BatchSize: 1, FlushEvery: time.Hour}, w, nil)
	defer p.Close()
	tn := uuid.New()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	var err error
	for i := 0; i < 10 && err == nil; i++ {
		err = p.Enqueue(ctx, Item{Tenant: tn, Telemetry: row()})
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected the full queue to block until the deadline, got %v", err)
	}
}

func TestRetriesTransientFailure(t *testing.T) {
	w := &fakeWriter{}
	w.fail.Store(2)
	p := New(Config{Workers: 1, BatchSize: 10, FlushEvery: time.Hour}, w, nil)
	tn := uuid.New()
	for i := 0; i < 10; i++ {
		p.Enqueue(context.Background(), Item{Tenant: tn, Telemetry: row()})
	}
	p.Close()
	if w.tel.Load() != 10 {
		t.Fatalf("after 2 transient failures got %d rows", w.tel.Load())
	}
}

// BenchmarkPipeline measures the in-process ingest path (routing,
// batching, hand-off) with a no-op writer: the ceiling the gateway can
// feed before PostgreSQL is involved.
func BenchmarkPipeline(b *testing.B) {
	w := &fakeWriter{}
	p := New(Config{Workers: 8, BatchSize: 1000, FlushEvery: 50 * time.Millisecond}, w, nil)
	tenants := make([]uuid.UUID, 16)
	for i := range tenants {
		tenants[i] = uuid.New()
	}
	r := row()
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			p.Enqueue(context.Background(), Item{Tenant: tenants[i%16], Telemetry: r})
			i++
		}
	})
	p.Close()
	b.ReportMetric(float64(w.tel.Load())/b.Elapsed().Seconds(), "rows/s")
}
