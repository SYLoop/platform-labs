// Package itest holds the integration suites that need PostgreSQL and
// Redis: tenant isolation (repository layer + row-level security),
// RBAC over HTTP, audit immutability and chain verification, retention
// and erasure evidence, governance end to end through the gateway,
// policy push + cache coherence, draining and half-open detection.
//
// They run against a throwaway PostgreSQL/Redis (CI service
// containers; locally scripts/test-integration.sh), never the shared
// instance: the suite re-keys the project roles.
//
//	ACP_TEST_ADMIN_DATABASE_URL=postgres://postgres:...@127.0.0.1:55432/postgres
//	ACP_TEST_REDIS_URL=redis://127.0.0.1:56379/0
package itest

import (
	"context"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/api"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/auth"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/cache"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/db"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/gateway"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/ingest"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/service"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

type env struct {
	adminDSN, ownerDSN, appDSN, platDSN string
	DB                                  *db.DB
	Store                               *store.Store
	Cache                               *cache.Cache
	Svc                                 *service.Service
	Redis                               *redis.Client
	Super                               *pgxpool.Pool // superuser on the test database
	log                                 *slog.Logger
}

var E *env

const platformToken = "itest-platform-token-0123456789"

func TestMain(m *testing.M) {
	admin, rurl := os.Getenv("ACP_TEST_ADMIN_DATABASE_URL"), os.Getenv("ACP_TEST_REDIS_URL")
	if admin == "" || rurl == "" {
		fmt.Println("SKIP integration suites: ACP_TEST_ADMIN_DATABASE_URL / ACP_TEST_REDIS_URL not set")
		os.Exit(0)
	}
	ctx := context.Background()
	name := fmt.Sprintf("acp_it_%d", time.Now().UnixNano()%1e9)
	pw := db.BootstrapPasswords{Owner: "ownerpw0123456789", App: "apppw0123456789x", Platform: "platpw0123456789", Replicator: "replpw0123456789"}
	if err := db.Bootstrap(ctx, admin, name, pw); err != nil {
		fmt.Println("bootstrap:", err)
		os.Exit(1)
	}
	u, _ := url.Parse(admin)
	dsn := func(user, pass string) string {
		v := *u
		v.User = url.UserPassword(user, pass)
		v.Path = "/" + name
		return v.String()
	}
	e := &env{adminDSN: admin, ownerDSN: dsn("acp_owner", pw.Owner), appDSN: dsn("acp_app", pw.App), platDSN: dsn("acp_platform", pw.Platform),
		log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))}
	conn, err := pgx.Connect(ctx, e.ownerDSN)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	if _, err := db.Migrate(ctx, conn, ""); err != nil {
		fmt.Println("migrate:", err)
		os.Exit(1)
	}
	if _, err := conn.Exec(ctx, `SELECT acp_ensure_partitions(45, 2)`); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	conn.Close(ctx)
	if e.DB, err = db.Open(ctx, e.appDSN, e.platDSN, 20, 5); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	sv := *u
	sv.Path = "/" + name
	if e.Super, err = pgxpool.New(ctx, sv.String()); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	ropt, _ := redis.ParseURL(rurl)
	e.Redis = redis.NewClient(ropt)
	e.Cache = cache.New(e.Redis)
	e.Store = store.New(e.DB)
	e.Svc = service.New(e.Store, e.Cache)
	E = e
	code := m.Run()
	e.DB.Close()
	e.Super.Close()
	os.Exit(code)
}

func ctx(t testing.TB) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return c
}

// newTenant creates a tenant and returns it with its admin API key.
func newTenant(t testing.TB, retention int, mode string) (store.Tenant, string) {
	t.Helper()
	secret := auth.NewSecret()
	tn, keyID, err := E.Store.CreateTenant(ctx(t), store.Actor{Name: "itest", Role: "platform_admin"},
		"t-"+uuid.NewString()[:8], retention, mode, auth.Hash(secret))
	if err != nil {
		t.Fatal(err)
	}
	return tn, auth.Format(auth.KindAPIKey, tn.ID, keyID, secret)
}

// apiKey mints a key with a role for a tenant.
func apiKey(t testing.TB, tn uuid.UUID, role auth.Role) string {
	t.Helper()
	secret := auth.NewSecret()
	k, err := E.Store.CreateAPIKey(ctx(t), tn, store.Actor{Name: "itest", Role: "tenant_admin"}, string(role)+"-key", string(role), auth.Hash(secret))
	if err != nil {
		t.Fatal(err)
	}
	return auth.Format(auth.KindAPIKey, tn, k.ID, secret)
}

// enrollToken mints an enrollment token.
func enrollToken(t testing.TB, tn uuid.UUID, uses int) string {
	t.Helper()
	secret := auth.NewSecret()
	id, _, err := E.Store.CreateEnrollmentToken(ctx(t), tn, store.Actor{Name: "itest", Role: "operator"}, "default", uses, time.Hour, auth.Hash(secret))
	if err != nil {
		t.Fatal(err)
	}
	return auth.Format(auth.KindEnrollment, tn, id, secret)
}

// stack is one control-plane instance (API + gateway) on httptest.
type stack struct {
	GW     *gateway.Gateway
	Ing    *ingest.Pipeline
	Srv    *httptest.Server
	cancel context.CancelFunc
}

func (s *stack) WS() string { return "ws" + strings.TrimPrefix(s.Srv.URL, "http") }

func newStack(t testing.TB, id string, gcfg gateway.Config) *stack {
	t.Helper()
	ing := ingest.New(ingest.Config{Workers: 2, BatchSize: 200, FlushEvery: 50 * time.Millisecond}, E.Store, E.log)
	gcfg.ID = id
	if gcfg.PresenceFlush == 0 {
		gcfg.PresenceFlush = 100 * time.Millisecond
	}
	gw := gateway.New(gcfg, E.Svc, ing, E.log)
	a := &api.API{Svc: E.Svc, Log: E.log, PlatformToken: platformToken, Gateway: gw, Ready: func() bool { return !gw.Draining() }}
	srv := httptest.NewServer(a.Handler())
	c, cancel := context.WithCancel(context.Background())
	go gw.Run(c)
	time.Sleep(50 * time.Millisecond) // pub/sub subscription established
	s := &stack{GW: gw, Ing: ing, Srv: srv, cancel: cancel}
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		cancel()
		ing.Close()
	})
	return s
}

func eventually(t testing.TB, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for: %s", d, what)
}
