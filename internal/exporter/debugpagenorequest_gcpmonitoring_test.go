//go:build request_type_gcpmonitoring

package exporter

import "testing"

// A gcpmonitoring playground reads a pasted answer, the JSON document the
// exporter makes of Cloud Monitoring's answers or, with format
// stackdriver_exporter, its Prometheus text, and sends no request: neither
// a call to the API nor a token's to the metadata server.
func TestAGCPMonitoringPlaygroundMakesNoRequest(t *testing.T) {
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	for _, c := range []struct{ format, transform, body, series string }{
		{"", "{type: jq}\nmetrics: [{name: cpu, items: '.series[]', expression: .value}]", `{"series": [{"value": 0.25}]}`, "cpu 0.25\n"},
		{", format: stackdriver_exporter", "{type: prometheus}", "# Cloud Monitoring's compute.googleapis.com/instance/cpu/utilization of gce_instance\n# TYPE stackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization gauge\nstackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization 0.25\n", "stackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization 0.25\n"},
	} {
		requirePlaygroundMakesNoRequest(t, playgroundCase{
			collector: func(name, addr string, source bool) string {
				if source {
					// The configured collector's token is asked of what it
					// reaches, as its calls are.
					t.Setenv("GCE_METADATA_HOST", addr)
				}
				return "name: " + name + "\nrequest: {type: gcpmonitoring, retry: {statuses: []}, api_url: 'http://" + addr + "', metrics: [{prefix: compute.googleapis.com/}]" + c.format + "}\ntransform: " + c.transform + "\n"
			},
			target: func(string) string { return "projects/prod-a" },
			body:   c.body, series: c.series,
		})
	}
	requirePlaygroundRefusesFiles(t, "gcpmonitoring")
}
