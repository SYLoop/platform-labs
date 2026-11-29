// mesh-demo: the sample workload for the Service Mesh Governance Platform.
//
// One static binary, two roles:
//
//	mesh-demo serve        HTTP service (storefront, inventory, clients)
//	mesh-demo get <url>    one HTTP GET, prints the status and body; used
//	                       from inside a pod to probe mesh policy, since
//	                       the distroless image has no shell or curl.
//
// The service reports who called it from the X-Forwarded-Client-Cert
// header that the Istio sidecar adds for mTLS connections, so every
// response shows the caller's SPIFFE identity (or that there was none).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type config struct {
	service  string // logical service name, e.g. storefront
	addr     string // listen address
	upstream string // base URL of the service /checkout calls, optional
}

func loadConfig() config {
	c := config{
		service:  os.Getenv("SERVICE_NAME"),
		addr:     os.Getenv("LISTEN_ADDR"),
		upstream: strings.TrimRight(os.Getenv("UPSTREAM_URL"), "/"),
	}
	if c.service == "" {
		c.service = "mesh-demo"
	}
	if c.addr == "" {
		c.addr = ":8080"
	}
	return c
}

// callerIdentity extracts the URI (SPIFFE ID) of the peer from an XFCC
// header such as `By=spiffe://...;Hash=...;Subject="";URI=spiffe://...`.
func callerIdentity(xfcc string) string {
	// With several proxies in the chain the last element is the nearest peer.
	elems := strings.Split(xfcc, ",")
	for _, kv := range strings.Split(elems[len(elems)-1], ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(kv), "URI="); ok {
			return v
		}
	}
	return ""
}

type reply struct {
	Service  string          `json:"service"`
	Caller   string          `json:"caller"`
	Items    []string        `json:"items,omitempty"`
	Upstream *upstreamResult `json:"upstream,omitempty"`
}

type upstreamResult struct {
	URL    string `json:"url"`
	Status int    `json:"status"`
	Body   string `json:"body"`
}

func newHandler(c config, client *http.Client) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok\n")
	})
	base := func(r *http.Request) reply {
		caller := callerIdentity(r.Header.Get("X-Forwarded-Client-Cert"))
		if caller == "" {
			caller = "none (no client certificate)"
		}
		return reply{Service: c.service, Caller: caller}
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, base(r))
	})
	mux.HandleFunc("GET /items", func(w http.ResponseWriter, r *http.Request) {
		rep := base(r)
		rep.Items = []string{"sku-1001 keyboard", "sku-1002 monitor", "sku-1003 dock"}
		writeJSON(w, http.StatusOK, rep)
	})
	mux.HandleFunc("GET /checkout", func(w http.ResponseWriter, r *http.Request) {
		rep := base(r)
		if c.upstream == "" {
			writeJSON(w, http.StatusNotImplemented, rep)
			return
		}
		res, err := get(r.Context(), client, c.upstream+"/items")
		if err != nil {
			rep.Upstream = &upstreamResult{URL: c.upstream + "/items", Body: err.Error()}
			writeJSON(w, http.StatusBadGateway, rep)
			return
		}
		rep.Upstream = res
		status := http.StatusOK
		if res.Status != http.StatusOK {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, rep)
	})
	return mux
}

func get(ctx context.Context, client *http.Client, url string) (*upstreamResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	return &upstreamResult{URL: url, Status: resp.StatusCode, Body: strings.TrimSpace(string(body))}, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func serve(c config) error {
	srv := &http.Server{
		Addr:              c.addr,
		Handler:           newHandler(c, &http.Client{Timeout: 5 * time.Second}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("serving", "service", c.service, "addr", c.addr, "upstream", c.upstream)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"serve"}
	}
	switch args[0] {
	case "serve":
		if err := serve(loadConfig()); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server failed", "err", err)
			os.Exit(1)
		}
	case "get":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "usage: mesh-demo get <url>")
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res, err := get(ctx, &http.Client{}, args[1])
		if err != nil {
			fmt.Printf("error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("HTTP %d\n%s\n", res.Status, res.Body)
		if res.Status >= 400 {
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (serve | get <url>)\n", args[0])
		os.Exit(2)
	}
}
