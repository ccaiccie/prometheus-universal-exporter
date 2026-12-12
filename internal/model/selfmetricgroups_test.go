package model

import "testing"

// Every group is on or off by default as SelfMetricsConfig.On says, and as
// written when it is; core is always on, and a request type left out is on.
func TestSelfMetricGroupsAreOnAsWrittenOrByDefault(t *testing.T) {
	defaults := map[SelfMetricGroup]bool{
		SelfMetricsCore: true, SelfMetricsErrors: true, SelfMetricsCapacity: true, SelfMetricsFeatures: true, SelfMetricsRuntime: true,
		SelfMetricsDetails: false, SelfMetricsPython: false, SelfMetricsHistograms: false, SelfMetricsAnswers: false, SelfMetricsPerRequest: false,
		SelfMetricsOTLP: true, SelfMetricsAllocator: true, SelfMetricsDiscovery: true, SelfMetricsSecretStores: true, SelfMetricsDebug: true,
		SelfMetricsType("sql"): true,
	}
	var none SelfMetricsConfig
	for group, want := range defaults {
		if got := none.On(group); got != want {
			t.Errorf("%s by default: %v, want %v", group, got, want)
		}
	}
	flipped := SelfMetricsConfig{Groups: SelfMetricGroups{
		Errors: new(false), Capacity: new(false), Features: new(false), Runtime: new(false),
		Details: new(true), Python: new(true), Histograms: new(true), Answers: new(true), PerRequest: new(true),
		Integrations: SelfMetricIntegrations{OTLP: new(false), Allocator: new(false), Discovery: new(false), SecretStores: new(false), Debug: new(false)},
		Types:        map[string]bool{"sql": false},
	}}
	for group, byDefault := range defaults {
		if want := group == SelfMetricsCore || !byDefault; flipped.On(group) != want {
			t.Errorf("%s written: %v, want %v", group, flipped.On(group), want)
		}
	}
}
