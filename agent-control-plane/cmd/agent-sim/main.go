// Command agent-sim runs N simulated endpoint agents against the
// control plane and prints a JSON summary when done.
//
//	ACP_ENROLLMENT_TOKEN=acpe.... agent-sim -api http://cp:8080 -gateways ws://cp:8080 -n 200 -duration 2m
//
// The enrollment token comes from the environment (never a flag).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/sim"
)

func main() {
	api := flag.String("api", "http://127.0.0.1:8080", "API base URL (enrollment)")
	gws := flag.String("gateways", "ws://127.0.0.1:8080", "comma-separated gateway base URLs")
	n := flag.Int("n", 100, "agents")
	dur := flag.Duration("duration", time.Minute, "run time after ramp")
	ramp := flag.Duration("ramp", 10*time.Second, "ramp-up time")
	tel := flag.Duration("telemetry", 5*time.Second, "telemetry interval")
	batch := flag.Int("batch", 5, "telemetry events per frame")
	tool := flag.Duration("toolcalls", 20*time.Second, "tool-call interval (0 = none)")
	shadow := flag.Float64("shadow", 0.1, "fraction of tool calls to non-allowlisted tools")
	secret := flag.Float64("secret", 0.02, "fraction of tool calls carrying a seeded secret")
	flag.Parse()
	token := os.Getenv("ACP_ENROLLMENT_TOKEN")
	if token == "" {
		fmt.Fprintln(os.Stderr, "ACP_ENROLLMENT_TOKEN required")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	client := &http.Client{Timeout: 15 * time.Second}
	cfg := &sim.Config{Gateways: strings.Split(*gws, ","), Version: "1.4.2", TelemetryInterval: *tel, TelemetryBatch: *batch,
		ToolCallInterval: *tool, ShadowFraction: *shadow, SecretFraction: *secret}
	st := sim.NewStats()
	ids := make([]sim.Identity, *n)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	var errs int
	var mu sync.Mutex
	for i := range ids {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			id, err := sim.Enroll(ctx, client, *api, token, fmt.Sprintf("sim-%05d", i), cfg.Version)
			if err != nil {
				mu.Lock()
				errs++
				mu.Unlock()
				return
			}
			ids[i] = id
		}(i)
	}
	wg.Wait()
	if errs > 0 {
		fmt.Fprintf(os.Stderr, "%d enrollments failed\n", errs)
		os.Exit(1)
	}
	runCtx, cancel := context.WithTimeout(ctx, *ramp+*dur)
	defer cancel()
	for i, id := range ids {
		a := sim.NewAgent(id, cfg, st, i)
		wg.Add(1)
		go func() { defer wg.Done(); a.Run(runCtx) }()
		time.Sleep(*ramp / time.Duration(*n))
	}
	<-runCtx.Done()
	wg.Wait()
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"agents": *n, "counters": st.Snapshot(),
		"connect_ms": st.ConnectMs.Summary(), "heartbeat_rtt_ms": st.HeartbeatMs.Summary()})
}
