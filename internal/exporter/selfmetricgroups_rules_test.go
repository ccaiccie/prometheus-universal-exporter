package exporter

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The discovery rules' families, which a build with the rules publishes
// beside the observers', are in the discovery group, as the observers' are,
// and http_exporter_rule_failures_total stays in the errors group.
func TestTheDiscoveryRulesFamiliesAreInTheDiscoveryGroup(t *testing.T) {
	for _, f := range discovery.RuleFamilies(nil, nil) {
		name := "http_exporter_" + f.Name
		if g, ok := familyGroup(name); !ok || g != model.SelfMetricsDiscovery {
			t.Errorf("%s is in group %q (%v), want %q", name, g, ok, model.SelfMetricsDiscovery)
		}
	}
	if g, _ := familyGroup("http_exporter_rule_failures_total"); g != model.SelfMetricsErrors {
		t.Errorf("http_exporter_rule_failures_total is in %q, want %q", g, model.SelfMetricsErrors)
	}
}
