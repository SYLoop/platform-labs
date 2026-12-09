// Command control-plane runs the Agent Control Plane.
//
//	control-plane serve       API + agent gateway (+ admin listener: /metrics, pprof)
//	control-plane migrate     apply schema migrations (owner role) and create partitions
//	control-plane retention   run the retention purge once and print the evidence records
//	control-plane partitions  create upcoming daily partitions
//	control-plane bootstrap   create the project roles + database on the shared PostgreSQL (admin DSN)
//
// Configuration is environment-only (README.md lists every variable);
// credentials never come from flags.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"

	"github.com/SYProds/platform-labs/agent-control-plane/internal/api"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/cache"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/db"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/gateway"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/ingest"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/metrics"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/service"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/store"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func must(k string) string {
	v := os.Getenv(k)
	if v == "" {
		fmt.Fprintf(os.Stderr, "missing required environment variable %s\n", k)
		os.Exit(2)
	}
	return v
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return n
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return d
	}
	return def
}

func main() {
	log := slog.New(traceLogHandler{slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})})
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(log)
	case "migrate":
		err = migrate(log)
	case "retention":
		err = retention(log)
	case "partitions":
		err = partitions(log)
	case "bootstrap":
		err = bootstrap(log)
	default:
		err = fmt.Errorf("unknown command %q (serve|migrate|retention|partitions)", cmd)
	}
	if err != nil {
		log.Error("exit", "cmd", cmd, "err", err)
		os.Exit(1)
	}
}

func bootstrap(log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	name := env("ACP_DATABASE_NAME", "agent_control_plane")
	err := db.Bootstrap(ctx, must("ACP_ADMIN_DATABASE_URL"), name, db.BootstrapPasswords{
		Owner: must("ACP_OWNER_PASSWORD"), App: must("ACP_APP_PASSWORD"), Platform: must("ACP_PLATFORM_PASSWORD"),
		Replicator: must("ACP_REPLICATOR_PASSWORD")})
	if err == nil {
		log.Info("bootstrapped", "database", name)
	}
	return err
}

func migrate(log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, must("ACP_OWNER_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	applied, err := db.Migrate(ctx, conn, os.Getenv("ACP_MIGRATE_UP_TO"))
	if err != nil {
		return err
	}
	var n int
	if err := conn.QueryRow(ctx, `SELECT acp_ensure_partitions(1, 7)`).Scan(&n); err != nil {
		return err
	}
	log.Info("migrated", "applied", applied, "partitions_created", n)
	return nil
}

func openDB(ctx context.Context) (*db.DB, error) {
	return db.Open(ctx, must("ACP_DATABASE_URL"), must("ACP_PLATFORM_DATABASE_URL"),
		int32(envInt("ACP_APP_POOL_MAX", 40)), int32(envInt("ACP_PLATFORM_POOL_MAX", 5)))
}

func retention(log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	d, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer d.Close()
	es, err := store.New(d).PurgeRetention(ctx, env("ACP_RETENTION_ACTOR", "retention-job"), time.Now())
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"evidence": es})
}

func partitions(log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	d, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer d.Close()
	n, err := db.EnsurePartitions(ctx, d.Platform, 1, 7)
	log.Info("partitions", "created", n)
	return err
}

func serve(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	host, _ := os.Hostname()
	gwID := env("ACP_GATEWAY_ID", host)

	shutdownTracing, err := setupTracing(ctx)
	if err != nil {
		return err
	}
	defer shutdownTracing(context.Background())

	startCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	d, err := openDB(startCtx)
	cancel()
	if err != nil {
		return err
	}
	defer d.Close()
	ropt, err := redis.ParseURL(must("ACP_REDIS_URL"))
	if err != nil {
		return err
	}
	ropt.PoolSize = envInt("ACP_REDIS_POOL", 64)
	rdb := redis.NewClient(ropt)
	defer rdb.Close()
	c := cache.New(rdb)
	if os.Getenv("ACP_CACHE_DISABLED") == "true" {
		c.SetEnabled(false)
	}
	st := store.New(d)
	svc := service.New(st, c)
	ing := ingest.New(ingest.Config{Workers: envInt("ACP_INGEST_WORKERS", 8), QueueSize: envInt("ACP_INGEST_QUEUE", 4096),
		BatchSize: envInt("ACP_INGEST_BATCH", 1000), FlushEvery: envDur("ACP_INGEST_FLUSH", 250*time.Millisecond)}, st, log)
	gw := gateway.New(gateway.Config{ID: gwID, HeartbeatInterval: envDur("ACP_HEARTBEAT", 10*time.Second),
		PingInterval: envDur("ACP_PING", 20*time.Second), PresenceFlush: envDur("ACP_PRESENCE_FLUSH", 5*time.Second)}, svc, ing, log)

	var ready atomic.Bool
	ready.Store(true)
	a := &api.API{Svc: svc, Log: log, PlatformToken: os.Getenv("ACP_PLATFORM_TOKEN"), Gateway: gw,
		Ready: func() bool { return ready.Load() && !gw.Draining() }}
	srv := &http.Server{Addr: env("ACP_LISTEN", ":8080"), Handler: traced(a.Handler()), ReadHeaderTimeout: 10 * time.Second}

	bg, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	go gw.Run(bg)
	go partitionLoop(bg, d, log)

	admin := &http.Server{Addr: env("ACP_ADMIN_LISTEN", ":9090"), Handler: adminMux(c, gw, ing), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := admin.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("admin listener", "err", err)
		}
	}()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("serving", "gateway_id", gwID, "listen", srv.Addr, "admin", admin.Addr, "cache_enabled", c.Enabled())

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}

	// Graceful shutdown: stop being ready, drain agents (they are told
	// to reconnect elsewhere), finish in-flight API requests, flush
	// presence and the ingest queues, then close the pools.
	ready.Store(false)
	drainTimeout := envDur("ACP_DRAIN_TIMEOUT", 25*time.Second)
	dctx, dcancel := context.WithTimeout(context.Background(), drainTimeout)
	res := gw.Drain(dctx, envDur("ACP_DRAIN_SPREAD", 5*time.Second))
	dcancel()
	log.Info("drained", "notified", res.Notified, "left_on_time", res.LeftOnTime, "force_closed", res.ForceClosed, "took", res.Took.String())
	sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer scancel()
	_ = srv.Shutdown(sctx)
	gw.Shutdown(sctx)
	depth := ing.Depth()
	ing.Close()
	log.Info("ingest flushed", "items_at_close", depth)
	_ = admin.Shutdown(sctx)
	return nil
}

func partitionLoop(ctx context.Context, d *db.DB, log *slog.Logger) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		c, cancel := context.WithTimeout(ctx, time.Minute)
		if n, err := db.EnsurePartitions(c, d.Platform, 1, 7); err != nil {
			log.Error("ensure partitions", "err", err)
		} else if n > 0 {
			log.Info("partitions created", "n", n)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// adminMux: internal-only listener (never routed publicly).
func adminMux(c *cache.Cache, gw *gateway.Gateway, ing *ingest.Pipeline) http.Handler {
	m := http.NewServeMux()
	m.Handle("GET /metrics", promhttp.HandlerFor(metrics.Registry, promhttp.HandlerOpts{}))
	m.HandleFunc("/debug/pprof/", pprof.Index)
	m.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	m.HandleFunc("/debug/pprof/profile", pprof.Profile)
	m.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	m.HandleFunc("/debug/pprof/trace", pprof.Trace)
	m.HandleFunc("GET /admin/state", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"connections": gw.Count(), "draining": gw.Draining(),
			"ingest_queue_depth": ing.Depth(), "cache_enabled": c.Enabled()})
	})
	m.HandleFunc("POST /admin/cache", func(w http.ResponseWriter, r *http.Request) {
		c.SetEnabled(r.URL.Query().Get("enabled") != "false")
		_ = json.NewEncoder(w).Encode(map[string]any{"cache_enabled": c.Enabled()})
	})
	return m
}
