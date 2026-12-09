//go:build request_type_gcpmonitoring

package config

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A gcpmonitoring collector that writes retry: {} retries none, unless the
// file's defaults set retry keys, which it takes as any collector does; one
// that writes retry: {attempts: 0} retries none whatever they set
// (GCPMONITORING.md, CONFIGURATION-FILES.md).
func TestAnEmptyRetryTakesTheDefaultsRetryKeys(t *testing.T) {
	collector := func(name, retry string) string {
		return "  - name: " + name + "\n    request: {type: gcpmonitoring, " + retry + "metrics: [{prefix: compute.googleapis.com/}]}\n    transform: {type: jq}\n    metrics: [{name: v, expression: .v}]\n"
	}
	for _, c := range []struct {
		defaults string
		attempts map[string]int
	}{
		{"", map[string]int{"plain": 2, "empty": 0, "none": 0}},
		{"defaults:\n  request: {retry: {attempts: 3}}\n", map[string]int{"plain": 3, "empty": 3, "none": 0}},
	} {
		document := c.defaults + "collectors:\n" + collector("plain", "") + collector("empty", "retry: {}, ") + collector("none", "retry: {attempts: 0}, ")
		cfg, err := Load(testutil.WriteFile(t, "config.yaml", document))
		if err != nil {
			t.Fatalf("%q: %v", c.defaults, err)
		}
		for _, x := range cfg.Collectors {
			if got, want := x.Request.Retry.Attempts, c.attempts[x.Name]; got != want {
				t.Errorf("defaults %q: collector %s retries %d times, want %d", c.defaults, x.Name, got, want)
			}
		}
	}
}
