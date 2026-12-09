// Command device-registry serves the fleet device registry API, or applies migrations.
//
// Usage: device-registry serve | migrate
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/go-chi/chi/v5"
)

// App owns the two HTTP servers: the public API and the internal admin port
// (metrics and pprof). Both are built by Wire and started by Run.
type App struct {
	API   *http.Server
	Admin *http.Server
	log   *slog.Logger
}

func NewApp(cfg config.Config, api *chi.Mux, admin *http.ServeMux, log *slog.Logger) *App {
	return &App{
		API:   &http.Server{Addr: cfg.HTTPAddr, Handler: api, ReadHeaderTimeout: 5 * time.Second},
		Admin: &http.Server{Addr: cfg.AdminAddr, Handler: admin, ReadHeaderTimeout: 5 * time.Second},
		log:   log,
	}
}

// Run blocks until ctx is cancelled or a server fails, then drains both servers.
func (a *App) Run(ctx context.Context) error {
	errc := make(chan error, 2)
	for _, srv := range []*http.Server{a.API, a.Admin} {
		go func(s *http.Server) {
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}(srv)
	}
	a.log.Info("serving", "api", a.API.Addr, "admin", a.Admin.Addr)

	var runErr error
	select {
	case runErr = <-errc:
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range []*http.Server{a.API, a.Admin} {
		_ = srv.Shutdown(shutdownCtx)
	}
	return runErr
}

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "serve" && os.Args[1] != "migrate") {
		fmt.Fprintln(os.Stderr, "usage: device-registry serve|migrate")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "device-registry:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cmd string) error {
	if cmd == "migrate" {
		store, cleanup, err := InitializeStore()
		if err != nil {
			return err
		}
		defer cleanup()
		return store.Migrate(ctx)
	}
	app, cleanup, err := InitializeApp()
	if err != nil {
		return err
	}
	defer cleanup()
	return app.Run(ctx)
}
