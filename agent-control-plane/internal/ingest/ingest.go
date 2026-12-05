// Package ingest is the telemetry / tool-call write path: a fixed pool
// of workers, each owning a bounded queue. Items are routed to a worker
// by tenant hash, so one worker owns a tenant's batches (bigger
// batches, no cross-worker row-lock contention on the inventory
// upserts). A full queue blocks the enqueuing gateway reader
// (backpressure travels to the agent over TCP) until the caller's
// context gives up.
package ingest

import (
	"context"
	"errors"
	"hash/fnv"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/metrics"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

var ErrClosed = errors.New("ingest: pipeline closed")

// Writer is the storage side (store.Store in production, fakes in
// benchmarks).
type Writer interface {
	InsertTelemetry(ctx context.Context, t uuid.UUID, rows []store.TelemetryRow) error
	InsertToolCalls(ctx context.Context, t uuid.UUID, recs []store.ToolCallRecord) error
}

// Item is one unit of ingest: a telemetry row or a tool-call record.
type Item struct {
	Tenant    uuid.UUID
	Telemetry *store.TelemetryRow
	ToolCall  *store.ToolCallRecord
}

type Config struct {
	Workers    int           // default 8
	QueueSize  int           // per worker, default 4096
	BatchSize  int           // rows per tenant batch, default 1000
	FlushEvery time.Duration // default 250ms
	// WriteTimeout bounds each batch transaction.
	WriteTimeout time.Duration // default 10s
}

type Pipeline struct {
	cfg    Config
	w      Writer
	shards []chan Item
	mu     sync.RWMutex
	closed bool
	wg     sync.WaitGroup
	log    *slog.Logger
}

func New(cfg Config, w Writer, log *slog.Logger) *Pipeline {
	if cfg.Workers <= 0 {
		cfg.Workers = 8
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 4096
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 1000
	}
	if cfg.FlushEvery <= 0 {
		cfg.FlushEvery = 250 * time.Millisecond
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = 10 * time.Second
	}
	p := &Pipeline{cfg: cfg, w: w, log: log}
	for i := 0; i < cfg.Workers; i++ {
		ch := make(chan Item, cfg.QueueSize)
		p.shards = append(p.shards, ch)
		p.wg.Add(1)
		go p.worker(ch)
	}
	return p
}

func (p *Pipeline) shard(t uuid.UUID) chan Item {
	h := fnv.New32a()
	h.Write(t[:])
	return p.shards[int(h.Sum32()%uint32(len(p.shards)))]
}

// Enqueue blocks while the tenant's queue is full, until ctx ends.
func (p *Pipeline) Enqueue(ctx context.Context, it Item) error {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return ErrClosed
	}
	ch := p.shard(it.Tenant)
	select {
	case ch <- it:
		return nil
	default:
	}
	start := time.Now()
	defer func() { metrics.IngestEnqueueWait.Observe(time.Since(start).Seconds()) }()
	select {
	case ch <- it:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Depth returns queued items across workers.
func (p *Pipeline) Depth() int {
	n := 0
	for _, ch := range p.shards {
		n += len(ch)
	}
	return n
}

// Close stops intake, flushes everything queued and waits for workers.
func (p *Pipeline) Close() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		for _, ch := range p.shards {
			close(ch)
		}
	}
	p.mu.Unlock()
	p.wg.Wait()
}

type batch struct {
	tel  []store.TelemetryRow
	tool []store.ToolCallRecord
}

func (p *Pipeline) worker(ch chan Item) {
	defer p.wg.Done()
	pending := map[uuid.UUID]*batch{}
	n := 0
	tick := time.NewTicker(p.cfg.FlushEvery)
	defer tick.Stop()
	flush := func() {
		for t, b := range pending {
			p.write(t, b)
		}
		clear(pending)
		n = 0
	}
	for {
		select {
		case it, ok := <-ch:
			if !ok {
				flush()
				return
			}
			b := pending[it.Tenant]
			if b == nil {
				b = &batch{}
				pending[it.Tenant] = b
			}
			if it.Telemetry != nil {
				b.tel = append(b.tel, *it.Telemetry)
			}
			if it.ToolCall != nil {
				b.tool = append(b.tool, *it.ToolCall)
			}
			n++
			if len(b.tel)+len(b.tool) >= p.cfg.BatchSize {
				p.write(it.Tenant, b)
				delete(pending, it.Tenant)
			}
		case <-tick.C:
			if n > 0 {
				flush()
			}
		}
		metrics.IngestQueued.WithLabelValues("all").Set(float64(p.Depth()))
	}
}

func (p *Pipeline) write(t uuid.UUID, b *batch) {
	if len(b.tel) > 0 {
		p.retry("telemetry", t, len(b.tel), func(ctx context.Context) error { return p.w.InsertTelemetry(ctx, t, b.tel) })
	}
	if len(b.tool) > 0 {
		p.retry("tool_calls", t, len(b.tool), func(ctx context.Context) error { return p.w.InsertToolCalls(ctx, t, b.tool) })
	}
}

// retry writes with a bounded number of attempts; a batch that still
// fails is dropped and counted (at-most-once beyond 3 attempts; the
// trade-off is documented in the README).
func (p *Pipeline) retry(stream string, t uuid.UUID, rows int, fn func(context.Context) error) {
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), p.cfg.WriteTimeout)
		start := time.Now()
		err := fn(ctx)
		cancel()
		if err == nil {
			metrics.IngestBatchSeconds.WithLabelValues(stream).Observe(time.Since(start).Seconds())
			metrics.IngestRows.WithLabelValues(stream).Add(float64(rows))
			return
		}
		metrics.IngestErrors.WithLabelValues(stream).Inc()
		if attempt >= 3 {
			if p.log != nil {
				p.log.Error("ingest batch dropped", "stream", stream, "tenant", t, "rows", rows, "err", err)
			}
			return
		}
		time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
	}
}
