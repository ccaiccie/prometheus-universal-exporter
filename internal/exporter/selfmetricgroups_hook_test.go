package exporter

import (
	"reflect"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The package's tests read families of every group as they read any other.
// A test whose configuration leaves web.self_metrics.groups out also sees
// the details and answers groups, which are off by default; one that writes
// any group sees exactly what it writes, as the tests of the defaults do.
func init() {
	selfMetricsHook.Set(func(cfg model.SelfMetricsConfig) model.SelfMetricsConfig {
		if reflect.ValueOf(cfg.Groups).IsZero() {
			cfg.Groups.Details, cfg.Groups.Answers = new(true), new(true)
		}
		return cfg
	})
}
