// Command fleetsim publishes virtual-device telemetry to EMQX.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/fleetsim"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/labpass"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/mqttx"
)

func main() {
	var (
		broker   = flag.String("broker", env("MQTT_URL", "127.0.0.1:1883"), "MQTT host:port")
		user     = flag.String("username", env("MQTT_USERNAME", ""), "MQTT username; empty uses the device id")
		pass     = flag.String("password", env("MQTT_PASSWORD", labpass.Dev()), "MQTT password")
		devices  = flag.Int("devices", 50, "virtual devices, 1..200")
		profile  = flag.String("profile", "lan-good", "network profile name")
		seed     = flag.Int64("seed", 1, "scenario seed")
		site     = flag.String("site", "lab", "site id")
		shard    = flag.String("shard", "", "shard i/N")
		duration = flag.Duration("duration", 0, "stop after this logical run; 0 runs until signal")
		metrics  = flag.String("metrics", "127.0.0.1:9098", "Prometheus listen address; empty disables")
	)
	flag.Parse()
	fleet, err := fleetsim.NewFleet(fleetsim.Scenario{
		Seed: *seed, Site: *site, Devices: *devices, Profile: *profile, Shard: *shard,
	})
	if err != nil {
		log.Fatal(err)
	}
	m := fleetsim.NewMetrics()
	if *metrics != "" {
		mux := http.NewServeMux()
		mux.Handle("/metrics", promhttp.HandlerFor(m.Reg, promhttp.HandlerOpts{}))
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		go func() { _ = http.ListenAndServe(*metrics, mux) }()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}
	var wg sync.WaitGroup
	for _, dev := range fleet.Devices {
		dev := dev
		wg.Add(1)
		go func() {
			defer wg.Done()
			runDevice(ctx, dev, *broker, *user, *pass, m)
		}()
	}
	wg.Wait()
}

func runDevice(ctx context.Context, dev *fleetsim.Device, broker, user, pass string, m *fleetsim.Metrics) {
	username := user
	if username == "" {
		username = dev.ID
	}
	clientID := fmt.Sprintf("dev-%s-%s", dev.Site, dev.ID)
	var session *mqttx.Session
	connect := func() error {
		s, err := mqttx.Dial(ctx, mqttx.Options{
			Addr: broker, ClientID: clientID, Username: username, Password: pass,
			KeepAlive: 30, SessionExpiry: 0,
		})
		if err != nil {
			return err
		}
		session = s
		m.Connected.Inc()
		return nil
	}
	if err := connect(); err != nil {
		log.Printf("%s connect: %v", dev.ID, err)
		return
	}
	defer func() {
		if session != nil {
			m.Connected.Dec()
			_ = session.Close()
		}
	}()
	tick := time.NewTicker(fleetsim.Tick)
	defer tick.Stop()
	wall := time.Now()
	for {
		select {
		case <-ctx.Done():
			off := dev.Kill(time.Now())
			_ = publish(ctx, session, off, m)
			return
		case <-tick.C:
			wall = wall.Add(fleetsim.Tick)
			for _, msg := range dev.Advance(fleetsim.Tick, wall) {
				if err := publish(ctx, session, msg, m); err != nil {
					m.Published.WithLabelValues(msg.Channel, "error").Inc()
					log.Printf("%s publish: %v", dev.ID, err)
					return
				}
			}
		}
	}
}

func publish(ctx context.Context, s *mqttx.Session, msg fleetsim.Out, m *fleetsim.Metrics) error {
	start := time.Now()
	err := s.Publish(ctx, mqttx.Message{
		Topic: msg.Topic, QoS: msg.QoS, Retain: msg.Retain, Payload: msg.Payload, User: msg.User,
	})
	m.Latency.Observe(time.Since(start).Seconds())
	if err != nil {
		return err
	}
	m.Published.WithLabelValues(msg.Channel, "ok").Inc()
	return nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
