package model

import (
	"log/slog"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// OTLPConfig is the otlp block: where and how often probe results, the
// self-metrics and the static targets with export_via_otlp are pushed.
type OTLPConfig struct {
	Enabled            bool              `yaml:"enabled"`
	Endpoint           string            `yaml:"endpoint"`
	Headers            map[string]string `yaml:"headers"`
	Timeout            Duration          `yaml:"timeout"`
	Interval           Duration          `yaml:"interval"`
	TLS                TLSConfig         `yaml:"tls"`
	ServiceName        string            `yaml:"service_name"`
	ResourceAttributes map[string]string `yaml:"resource_attributes"`
	// ProbeAttributes adds collector and target attributes to the points a
	// probe queues, so probes of different targets or collectors answering
	// the same series are exported apart (exporter/otlpqueue.go).
	ProbeAttributes bool `yaml:"probe_attributes"`
	// Compression of the export requests: gzip, the default, or none.
	Compression string `yaml:"compression"`
	// MaxPendingPoints bounds the data points waiting for export while the
	// endpoint is failing; past it the oldest are dropped.
	MaxPendingPoints int `yaml:"max_pending_points"`
	// BatchMaxSize and BatchMaxBytes bound one export request: the data
	// points it carries, and the bytes of its body before compression. An
	// export of more is sent as several requests (exporter/otlpdeliver.go).
	BatchMaxSize  int      `yaml:"batch_max_size"`
	BatchMaxBytes ByteSize `yaml:"batch_max_bytes"`
	// UnreadyAfterFailures makes /ready answer 503 after this many failed
	// exports in a row; 0, the default, leaves readiness to the configuration.
	// At most MaxOTLPUnreadyAfterFailures.
	UnreadyAfterFailures int `yaml:"unready_after_failures"`
	// RetryJitter shortens each backoff wait between retries of an export
	// request by a random fraction of it, up to this one, from 0, the
	// default, which waits exactly, to 1; a Retry-After the endpoint asks
	// for is waited in full (exporter/otlpdeliver.go).
	RetryJitter float64 `yaml:"retry_jitter"`
	// Logs forwards the exporter's own log over OTLP to the same collector,
	// with the block's headers, TLS, compression and timeout
	// (exporter/otlplogs.go).
	Logs OTLPLogsConfig `yaml:"logs"`
	// Traces exports a trace of each probe and static target scrape that
	// took otlp.traces.threshold or longer, or with errors one that failed,
	// to the same collector (exporter/otlptraces.go).
	Traces OTLPTracesConfig `yaml:"traces"`
	// MetricNames is how the export names metrics: prometheus, the
	// default, as the exposition writes them, or otel, as OpenTelemetry
	// names them, a counter without _total and a unit suffix moved into
	// the metric's unit (exporter/otlpnames.go).
	MetricNames string `yaml:"metric_names"`
	// ExponentialHistograms sends the exporter's own duration histograms as
	// OTLP exponential histograms, whose buckets follow the observed
	// durations, instead of with fixed classic buckets. Off by default: the
	// receiver must support them, and Prometheus' OTLP endpoint stores them
	// as native histograms only when it ingests those.
	ExponentialHistograms bool `yaml:"exponential_histograms"`
	// Scope is the instrumentation scope the export's metrics and log
	// records are sent under; nil is DefaultOTLPScopeName without a
	// version.
	Scope *OTLPScopeConfig `yaml:"scope"`
	// ExporterInstance names the replica that sends the export on every
	// resource it sends, metrics and log records alike, so the data of
	// replicas that share a service name stays apart (exporter/otlp.go).
	ExporterInstance OTLPExporterInstanceConfig `yaml:"exporter_instance"`
}

// OTLPExporterInstanceConfig is otlp.exporter_instance: whether every
// exported resource carries an attribute naming this replica, under which
// key, and with which value. A missing value is filled in at load
// (config.validateOTLP): the --allocator.member name in allocator mode,
// otherwise the host name.
type OTLPExporterInstanceConfig struct {
	Enabled   bool   `yaml:"enabled"`
	Attribute string `yaml:"attribute"`
	Value     string `yaml:"value"`
}

// UnmarshalYAML reads otlp.exporter_instance, refusing settings that enabled
// does not switch on or off (decodeSwitchedBlock).
func (o *OTLPExporterInstanceConfig) UnmarshalYAML(n *yaml.Node) error {
	type plain OTLPExporterInstanceConfig
	return decodeSwitchedBlock(n, (*plain)(o), "model.OTLPExporterInstanceConfig", "otlp.exporter_instance")
}

// DefaultOTLPExporterInstanceAttribute is the default of
// otlp.exporter_instance.attribute. It is not service.instance.id, which
// Prometheus' OTLP receiver turns into every series' instance label, and
// which a static target's otlp.instance_id sets to the target's name.
const DefaultOTLPExporterInstanceAttribute = "pue.exporter.instance"

// OTLPScopeConfig is otlp.scope: the name and version of the
// instrumentation scope of the export.
type OTLPScopeConfig struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
}

// DefaultOTLPScopeName is the instrumentation scope of the export when
// otlp.scope is left out.
const DefaultOTLPScopeName = "prometheus-universal-exporter"

// The values of otlp.metric_names.
const (
	OTLPMetricNamesPrometheus = "prometheus"
	OTLPMetricNamesOTel       = "otel"
)

// OTLPLogsConfig is otlp.logs: whether the exporter's own log lines are
// exported too, where to, from which level, and how many may wait.
type OTLPLogsConfig struct {
	Enabled bool `yaml:"enabled"`
	// Endpoint is the OTLP/HTTP logs endpoint; left out, otlp.endpoint with
	// its /v1/metrics made /v1/logs.
	Endpoint string `yaml:"endpoint"`
	// Level is the least level of a line exported: debug, info, the
	// default, warn or error, whatever --log.level writes to stderr.
	Level    string   `yaml:"level"`
	Interval Duration `yaml:"interval"`
	// MaxPendingRecords bounds the lines waiting for export; past it a new
	// line is dropped rather than waited for.
	MaxPendingRecords int `yaml:"max_pending_records"`
}

// UnmarshalYAML reads otlp.logs, refusing settings that enabled does not
// switch on or off (decodeSwitchedBlock).
func (o *OTLPLogsConfig) UnmarshalYAML(n *yaml.Node) error {
	type plain OTLPLogsConfig
	return decodeSwitchedBlock(n, (*plain)(o), "model.OTLPLogsConfig", "otlp.logs")
}

// The defaults of otlp.logs.interval and otlp.logs.max_pending_records.
// A log line is wanted soon after it is written, so the interval is far
// shorter than the metrics'.
const (
	DefaultOTLPLogsInterval          = 5 * time.Second
	DefaultOTLPLogsMaxPendingRecords = 10000
)

// OTLPTracesConfig is otlp.traces: whether to export a trace of each probe
// and static target scrape that took Threshold or longer, with Errors of
// each that failed, with ParentBased of each that its caller sampled, and
// of a SampleRatio share of the rest, at most MaxPerSecond per second;
// where to send them; and how many spans may wait.
type OTLPTracesConfig struct {
	Enabled bool `yaml:"enabled"`
	// Endpoint is the OTLP/HTTP traces endpoint; left out, otlp.endpoint
	// with its /v1/metrics made /v1/traces.
	Endpoint string `yaml:"endpoint"`
	// Threshold is the least duration of a probe or a scrape whose trace is
	// exported.
	Threshold Duration `yaml:"threshold"`
	// Errors exports the trace of every probe or scrape that failed too,
	// however long it took.
	Errors bool `yaml:"errors"`
	// ParentBased exports the trace of a probe whose caller's traceparent
	// has its sampled flag set, as the caller's tracer recorded its part.
	ParentBased bool `yaml:"parent_based"`
	// SampleRatio is the share, from 0 to 1, of the other traces exported,
	// decided from the trace id as OpenTelemetry's consistent probability
	// sampling decides it, so that every tracer that samples the same trace
	// id at the same ratio decides alike.
	SampleRatio float64 `yaml:"sample_ratio"`
	// MaxPerSecond caps the traces exported a second, whatever kept them;
	// 0 is no cap.
	MaxPerSecond int      `yaml:"max_per_second"`
	Interval     Duration `yaml:"interval"`
	// MaxPendingSpans bounds the spans waiting for export; a trace that
	// finds no room for all of its spans is dropped whole rather than
	// waited for.
	MaxPendingSpans int `yaml:"max_pending_spans"`
	// Propagate sends the trace context to the targets: each request of a
	// probe or a scrape carries its traceparent, and with the trace export
	// off a probe's caller's is passed on as it came.
	Propagate bool `yaml:"propagate"`
}

// UnmarshalYAML reads otlp.traces, refusing settings that enabled does not
// switch on or off (decodeSwitchedBlock).
func (o *OTLPTracesConfig) UnmarshalYAML(n *yaml.Node) error {
	type plain OTLPTracesConfig
	return decodeSwitchedBlock(n, (*plain)(o), "model.OTLPTracesConfig", "otlp.traces")
}

// The defaults of otlp.traces: a probe that takes a second is slow next to
// the milliseconds most take, and a trace is wanted soon after the probe, as
// a log line is.
const (
	DefaultOTLPTracesThreshold       = time.Second
	MinOTLPTracesThreshold           = time.Millisecond
	DefaultOTLPTracesInterval        = 5 * time.Second
	DefaultOTLPTracesMaxPendingSpans = 10000
)

// LogLevel reads a log level as --log.level and otlp.logs.level take it:
// debug, info, warn or error, in any case.
func LogLevel(name string) (slog.Level, bool) {
	switch strings.ToLower(name) {
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	}
	return slog.LevelInfo, false
}

// UnmarshalYAML reads otlp, refusing settings that enabled does not switch
// on or off (decodeSwitchedBlock).
func (o *OTLPConfig) UnmarshalYAML(n *yaml.Node) error {
	type plain OTLPConfig
	return decodeSwitchedBlock(n, (*plain)(o), "model.OTLPConfig", "otlp")
}

// MaxOTLPUnreadyAfterFailures is the maximum of
// otlp.unready_after_failures. The status page shows when the failed export
// that made the exporter unready ended, under whatever threshold a reload
// sets during a run of failures, so it keeps the end of each failure of the
// run up to this maximum (exporter/otlpstatus.go); the bound keeps that to a few
// kilobytes. A thousand failed exports take 17 minutes at the minimum
// otlp.interval, 1s, and over 8 hours at the default, 30s.
const MaxOTLPUnreadyAfterFailures = 1000

// DefaultOTLPMaxPendingPoints is otlp.max_pending_points when unset.
const DefaultOTLPMaxPendingPoints = 100000

// The defaults of otlp.batch_max_size and otlp.batch_max_bytes, and the
// minimum of otlp.batch_max_bytes. 8192 data points is what the OpenTelemetry
// Collector's batch processor sends at once, and 4MiB is the largest message
// a gRPC receiver accepts by default, well under the 20MiB of OTLP/HTTP.
const (
	DefaultOTLPBatchMaxSize  = 8192
	DefaultOTLPBatchMaxBytes = 4 << 20
	MinOTLPBatchMaxBytes     = 64 << 10
)

// The values of otlp.compression.
const (
	OTLPCompressionGzip = "gzip"
	OTLPCompressionNone = "none"
)
