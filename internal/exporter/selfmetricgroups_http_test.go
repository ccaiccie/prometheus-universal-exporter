//go:build !select_request_types || request_type_http

package exporter

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// Every family the self-metrics carry, with every group on, belongs to a
// group: so web.self_metrics.groups switches each of them.
func TestEverySelfMetricFamilyHasAGroup(t *testing.T) {
	target := testutil.Serving(t, "text/plain", "value=42\n")
	server := verboseServer(t, true, featuresCollector("first"), pythonCollector("scripted", `metric(name="v", value=1)`))
	server.manager.Get().OTLP = otlpConfig("http://otel.invalid:4318/v1/metrics")
	probeOnce(t, server, "/probe?collector=first&target="+url.QueryEscape(target.URL), nil)
	probeOnce(t, server, "/probe?collector=scripted&target="+url.QueryEscape(target.URL), nil)
	seen := map[string]bool{}
	for _, m := range server.selfMetricSet().Metrics {
		seen[m.Name] = true
	}
	for name := range selfMetricHelp {
		seen[name] = true
	}
	for _, d := range selfMetricDescriptors {
		seen[d.Name] = true
	}
	for name := range seen {
		if _, ok := familyGroup(name); !ok && !unbuiltTypeFamily(name) {
			t.Errorf("%s belongs to no group", name)
		}
	}
}

// unbuiltTypeFamily reports whether name is a family of a request type's
// own of a type this build left out, which is in no group.
func unbuiltTypeFamily(name string) bool {
	for _, d := range selfMetricDescriptors {
		if d.Name == name && d.Group == "" {
			for _, rt := range fetch.RequestTypes {
				if slices.Contains(rt.Families, name) {
					return false
				}
			}
			return true
		}
	}
	return false
}

// By default the core, errors, capacity, features, types, integrations and
// runtime groups are published, and details, python, histograms, answers and
// per_request are not.
func TestTheDefaultSelfMetricGroups(t *testing.T) {
	target := testutil.Serving(t, "text/plain", "value=42\n")
	server := verboseServer(t, false, testutil.Collector("plain", "text"))
	probeOnce(t, server, "/probe?collector=plain&target="+url.QueryEscape(target.URL), nil)
	metrics := selfMetrics(t, server)
	for _, want := range []string{
		`http_exporter_scrapes_total{collector="plain"} 1`,
		`http_exporter_probe_duration_seconds_count{collector="plain",kind="probe"} 1`,
		`http_exporter_parse_errors_total{collector="plain"} 0`,
		`http_exporter_probes_in_flight{collector="plain"} 0`,
		"http_exporter_trips_waiting 0",
		"\ngo_goroutines ",
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("no %s by default:\n%s", want, metrics)
		}
	}
	for _, unwanted := range []string{
		"http_exporter_scrape_http_status_code", "http_exporter_scrape_duration_seconds", "http_exporter_metrics_emitted_total",
		"http_exporter_python_pool_workers", "http_exporter_collector_scrape_duration_seconds",
		"http_exporter_answer_bytes_total", "http_exporter_answer_gzip_level", "http_method=",
		// The features plain does not use.
		"http_exporter_cache_", "http_exporter_backoff_skipped_total", "http_exporter_login", "http_exporter_rate_limit_", "http_exporter_pages_fetched_total",
	} {
		if strings.Contains(metrics, unwanted) {
			t.Errorf("%s is published by default:\n%s", unwanted, metrics)
		}
	}
}

// A group switched off takes all its families away, over OTLP as on the
// endpoint, and core stays; an integration and a request type are switched
// one by one.
func TestASelfMetricGroupSwitchedOffTakesItsFamiliesAway(t *testing.T) {
	target := testutil.Serving(t, "text/plain", "value=42\n")
	cfg := &model.Config{Collectors: []model.Collector{featuresCollector("cached")}, OTLP: otlpConfig("http://otel.invalid:4318/v1/metrics")}
	cfg.Web.SelfMetrics.Groups = model.SelfMetricGroups{
		Errors: new(false), Capacity: new(false), Features: new(false), Runtime: new(false),
		Integrations: model.SelfMetricIntegrations{OTLP: new(false)},
		Types:        map[string]bool{"http": false},
	}
	if err := config.Validate(cfg); err != nil {
		t.Fatal(err)
	}
	server := NewServer(config.NewManager(cfg, "", nil), "python3", nil)
	probeOnce(t, server, "/probe?collector=cached&target="+url.QueryEscape(target.URL), nil)
	for _, m := range server.selfMetricSet().Metrics {
		group, _ := familyGroup(m.Name)
		if group != model.SelfMetricsCore {
			t.Errorf("%s of %s is published with only core on", m.Name, group)
		}
	}
	if metrics := selfMetrics(t, server); !strings.Contains(metrics, `http_exporter_scrapes_total{collector="cached"} 1`) {
		t.Errorf("core is not published:\n%s", metrics)
	}
	cfg.Web.SelfMetrics.Groups.Integrations.OTLP = nil
	if metrics := selfMetrics(t, server); !strings.Contains(metrics, "http_exporter_otlp_exports_total") {
		t.Errorf("the otlp integration at its default is not published:\n%s", metrics)
	}
}

// web.self_metrics.groups.types switches a request type's own families; a
// type it leaves out is on.
func TestARequestTypesGroupIsSwitchedByName(t *testing.T) {
	cfg := model.SelfMetricsConfig{Groups: model.SelfMetricGroups{Types: map[string]bool{"sql": false, "sshfile": true}}}
	for requestType, want := range map[string]bool{"sql": false, "sshfile": true, "gcpmonitoring": true} {
		if got := cfg.On(model.SelfMetricsType(requestType)); got != want {
			t.Errorf("%s: on is %v, want %v", requestType, got, want)
		}
	}
	for name, rt := range fetch.RequestTypes {
		for _, family := range rt.Families {
			if group, _ := familyGroup(family); group != model.SelfMetricsType(name) && group != model.SelfMetricsDetails {
				t.Errorf("%s of %s is in %s", family, name, group)
			}
		}
	}
}
