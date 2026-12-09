package gcpmonitoring

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/gcpmonitoringtest"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A DELTA series is a gauge of its newest point's change, which an
// aggregation with ALIGN_RATE makes a rate.
func TestADeltaSeriesIsItsNewestPoint(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Series = []gcpmonitoringtest.Series{deltaSeries([]int{3, 2}, []string{at(2 * time.Minute), at(3 * time.Minute)})}
	})
	c := gcpCollector(t, api, func(c *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics = []Metric{{Type: "compute.googleapis.com/instance/disk/read_ops_count"}}
		c.Request.Format = formatStackdriver
	})
	resp, err := scrape(t, c, "prod-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Body), "# TYPE stackdriver_gce_instance_compute_googleapis_com_instance_disk_read_ops_count gauge\n") || !strings.Contains(string(resp.Body), "} 3\n") {
		t.Errorf("answer\n%s\nwant a gauge of 3", resp.Body)
	}
}

// A DISTRIBUTION is a histogram: cumulative buckets by their upper bound,
// +Inf the count, the sum the mean times the count.
func TestADistributionIsAHistogram(t *testing.T) {
	freshState(t)
	api := distributionAPI(t)
	doc := scrapeDoc(t, gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics = []Metric{{Prefix: "loadbalancing.googleapis.com/"}}
	}), "prod-a", nil)
	h := doc.Series[0].Distribution
	if h == nil || h.Count != 10 || h.Sum != 125 || len(h.Buckets) != 4 {
		t.Fatalf("histogram %+v", h)
	}
	counts := []float64{h.Buckets[0].Count, h.Buckets[1].Count, h.Buckets[2].Count, h.Buckets[3].Count}
	if !slices.Equal(counts, []float64{1, 3, 6, 10}) || h.Buckets[1].LE != 10 {
		t.Errorf("buckets %+v", h.Buckets)
	}
}

// With format stackdriver_exporter, the answer is Prometheus text in
// stackdriver_exporter's names: metric labels, then resource labels, unit,
// and the metadata labels asked for; one help per name, the type's
// description, after a comment naming the type it is of; a histogram for a
// distribution.
func TestStackdriverExporterNames(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Series[0].JSON["metadata"] = map[string]any{"systemLabels": map[string]any{"machine_type": "e2-small"}}
	})
	c := gcpCollector(t, api, func(c *model.Collector, r *GCPMonitoringConfig) {
		c.Request.Format, r.Timestamps = formatStackdriver, true
		r.MetadataLabels = []string{"system.machine_type"}
	})
	resp, err := scrape(t, c, "prod-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `# Cloud Monitoring's compute.googleapis.com/instance/cpu/utilization of gce_instance
# HELP stackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization CPU utilization.
# TYPE stackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization gauge
stackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization{instance_name="web-1",project_id="prod-a",zone="europe-west1-b",unit="10^2.%",metadata_system_machine_type="e2-small"} 0.25 ` + itoaMillis(now.Add(-5*time.Minute)) + "\n"
	if string(resp.Body) != want {
		t.Errorf("got\n%s\nwant\n%s", resp.Body, want)
	}
	api2 := distributionAPI(t)
	h := gcpCollector(t, api2, func(c *model.Collector, r *GCPMonitoringConfig) {
		c.Name, c.Request.Format, r.Metrics = "histogram", formatStackdriver, []Metric{{Prefix: "loadbalancing.googleapis.com/"}}
	})
	resp, err = scrape(t, h, "prod-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"# Cloud Monitoring's loadbalancing.googleapis.com/https/total_latencies of https_lb_rule, written stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_bucket, stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_sum and stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_count",
		"# TYPE stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies histogram",
		`stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_bucket{project_id="prod-a",unit="ms",le="10"} 3`,
		`stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_bucket{project_id="prod-a",unit="ms",le="+Inf"} 10`,
		`stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_sum{project_id="prod-a",unit="ms"} 125`,
	} {
		if !strings.Contains(string(resp.Body), line+"\n") {
			t.Errorf("no %s in\n%s", line, resp.Body)
		}
	}
}

// Two series whose labels, normalized, are one series' to Prometheus, as a
// resource label left out for a metric label's name gives, are written
// once, so the scrape's check does not refuse the whole answer.
func TestSeriesOneToPrometheusAreWrittenOnce(t *testing.T) {
	two := []series{
		{Type: "x.googleapis.com/a", Kind: "GAUGE", ResourceType: "r", MetricLabels: map[string]string{"zone": "a"}, ResourceLabels: map[string]string{"zone": "b"}, Value: 1},
		{Type: "x.googleapis.com/a", Kind: "GAUGE", ResourceType: "r", MetricLabels: map[string]string{"zone": "a"}, ResourceLabels: map[string]string{"zone": "c"}, Value: 2},
		{Type: "x.googleapis.com/a", Kind: "GAUGE", ResourceType: "r", MetricLabels: map[string]string{"zone": "a", "empty": ""}, Value: 3},
	}
	text := string(exposition(two, false))
	if n := strings.Count(text, "stackdriver_r_x_googleapis_com_a{"); n != 1 {
		t.Errorf("%d samples, want one:\n%s", n, text)
	}
}

// A name is made of ASCII letters and digits alone, so a user label's key
// in another script still makes a label Prometheus text can hold.
func TestANormalizedNameIsASCII(t *testing.T) {
	for name, want := range map[string]string{
		"compute.googleapis.com/instance/cpu/utilization": "compute_googleapis_com_instance_cpu_utilization",
		"équipe":     "quipe",
		"team-café":  "team_caf",
		"ünïcödé":    "n_c_d",
		"Zone_Name1": "zone_name1",
	} {
		if got := normalize(name); got != want {
			t.Errorf("normalize(%q) = %q, want %q", name, got, want)
		}
	}
}
