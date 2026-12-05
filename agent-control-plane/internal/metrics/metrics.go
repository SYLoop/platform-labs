// Package metrics holds the Prometheus instruments, served on the
// admin listener's /metrics with the Go runtime and process collectors.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

var (
	Registry = prometheus.NewRegistry()

	Connections = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "acp_gateway_connections", Help: "Live agent connections on this gateway."})
	ConnectsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_gateway_connects_total", Help: "Agent connection attempts by outcome."}, []string{"outcome"})
	DisconnectsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_gateway_disconnects_total", Help: "Agent disconnects by reason."}, []string{"reason"})
	ConnectSeconds = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "acp_gateway_connect_seconds", Help: "Upgrade to welcome sent (auth + policy resolution).",
		Buckets: prometheus.ExponentialBuckets(0.0005, 2, 16)})
	FramesTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_gateway_frames_total", Help: "Frames received from agents by type."}, []string{"type"})
	PolicyPushes = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "acp_policy_push_frames_total", Help: "Policy frames sent to connected agents."})
	PolicyPropagation = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "acp_policy_propagation_seconds", Help: "Policy pushed_at to agent ack received.",
		Buckets: prometheus.ExponentialBuckets(0.005, 2, 14)})
	Draining = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "acp_gateway_draining", Help: "1 while the gateway drains."})

	IngestQueued = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "acp_ingest_queue_depth", Help: "Items waiting in the ingest queue."}, []string{"stream"})
	IngestRows = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_ingest_rows_committed_total", Help: "Rows committed by the ingest workers."}, []string{"stream"})
	IngestBatchSeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "acp_ingest_batch_seconds", Help: "Batch write latency.",
		Buckets: prometheus.ExponentialBuckets(0.001, 2, 14)}, []string{"stream"})
	IngestErrors = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_ingest_errors_total", Help: "Failed batch writes."}, []string{"stream"})
	IngestEnqueueWait = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "acp_ingest_enqueue_wait_seconds", Help: "Time a gateway reader blocked on a full ingest queue (backpressure).",
		Buckets: prometheus.ExponentialBuckets(0.00001, 4, 12)})

	CacheRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_cache_requests_total", Help: "Cache lookups by cache and result."}, []string{"cache", "result"})
	DBQueries = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_db_queries_total", Help: "Repository calls that reached PostgreSQL, by operation."}, []string{"op"})
	DBQuerySeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "acp_db_query_seconds", Help: "Repository call latency by operation.",
		Buckets: prometheus.ExponentialBuckets(0.0002, 2, 16)}, []string{"op"})

	GovernanceFindings = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_governance_findings_total", Help: "Governance findings by kind and severity."}, []string{"kind", "severity"})
	Redactions = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_governance_redactions_total", Help: "Redactions applied by detector."}, []string{"detector"})
	ToolDecisions = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "acp_governance_tool_calls_total", Help: "Tool calls by decision."}, []string{"decision"})

	HTTPRequests = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "acp_http_request_seconds", Help: "API latency by route and status.",
		Buckets: prometheus.ExponentialBuckets(0.0005, 2, 16)}, []string{"route", "code"})
)

func init() {
	Registry.MustRegister(
		collectors.NewGoCollector(collectors.WithGoCollectorRuntimeMetrics(collectors.MetricsAll)),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		Connections, ConnectsTotal, DisconnectsTotal, ConnectSeconds, FramesTotal, PolicyPushes, PolicyPropagation, Draining,
		IngestQueued, IngestRows, IngestBatchSeconds, IngestErrors, IngestEnqueueWait,
		CacheRequests, DBQueries, DBQuerySeconds,
		GovernanceFindings, Redactions, ToolDecisions, HTTPRequests,
	)
}
