//go:build !discovery_rules

package config

import (
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A build without the discovery rules refuses observers, and a
// discovered_targets entry that names them or has another key of a rule,
// saying which build tag has them; its inline entries are read as ever.
func TestABuildWithoutTheRulesRefusesThem(t *testing.T) {
	for _, text := range []string{
		"interval: 1m\nobservers:\n  - name: a\n    dns_sd: {names: [a.test], type: A, port: 1}\n",
		"interval: 1m\ndiscovered_targets:\n  - name: a\n    observers: [a]\n    match: {type: dns}\n    collector: a\n",
		"interval: 1m\ndiscovered_targets:\n  - name: a\n    match: {type: dns}\n    collector: a\n",
		"interval: 1m\ndiscovered_targets:\n  - name: a\n    when: .ready\n    collector: a\n",
	} {
		_, err := LoadStaticTargets(testutil.WriteFile(t, "targets.yaml", text))
		if err == nil || !strings.Contains(err.Error(), "build with the discovery_rules tag") {
			t.Errorf("%v", err)
		}
	}
}
