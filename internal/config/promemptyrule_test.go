package config

import (
	"slices"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// withRules is the collector with a copy of the rules, which the check
// fills the defaults of.
func withRules(x *model.Collector, rules []model.MetricRule) *model.Collector {
	copied := *x
	copied.Metrics = slices.Clone(rules)
	for i := range copied.Metrics {
		copied.Metrics[i].Labels = slices.Clone(copied.Metrics[i].Labels)
	}
	return &copied
}
