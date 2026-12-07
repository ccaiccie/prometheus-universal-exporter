//go:build request_type_gcpmonitoring

package allocator

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// The allocator, built with the opt-in gcpmonitoring type as the exporters
// it serves are, takes its collectors, static targets and probe jobs: a
// project is a target it allocates as any other, and a URL is refused. A
// discovered_targets entry of gcp_projects sources is checked with a
// project in place of a discovered one, which a gcpmonitoring collector
// takes.
func TestTheAllocatorTakesGCPMonitoringCollectors(t *testing.T) {
	collectors := `collectors:
  - name: gcp
    request:
      type: gcpmonitoring
      metrics: [{prefix: compute.googleapis.com/}]
      credentials_file: MISSING/key.json
    transform: {type: jq}
    metrics:
      - name: v
        items: .series[]
        expression: .value
`
	targets := "interval: 5m\ntargets:\n  - name: eu\n    collector: gcp\n    target: "
	checkAllocatorTakes(t, optInInputs{
		collectors: collectors,
		targets:    targets + "projects/eu-monitoring\n",
		probes:     "probe_jobs:\n  - name: projects\n    collector: gcp\n    targets: [projects/prod-a, prod-b]\n",
		refused:    targets + "https://monitoring.googleapis.com\n",
		why:        "is no project, folder or organization",
	})
	dir := t.TempDir()
	p := Paths{
		Config:        testutil.WriteIn(t, dir, "main.yaml", collectors),
		StaticTargets: testutil.WriteIn(t, dir, "targets.yaml", "interval: 5m\ndiscovered_targets:\n  - name: eu\n    collector: gcp\n    discovery:\n      - gcp_projects:\n          parents: [folders/123]\n"),
	}
	if _, err := LoadInputs(p); err != nil {
		t.Errorf("a gcp_projects entry: %v", err)
	}
}
