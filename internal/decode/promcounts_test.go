package decode

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The decoder of a prometheus transform stops at the first series past
// limits.max_metrics that the transform keeps. It counted every series a
// rule matches, the ones the rule then carries on without among them, so a
// scrape of which the rules kept a few failed for the many they dropped.
// Now a family counts only when a rule is sure to make a series of each of
// its series (prometheusCounts), and the others are kept without counting,
// for the transform to count what it makes of them. These tests say which
// rule is sure to, for a metric of each type.

// Which series of a prometheus transform count while they are decoded is
// asked of the rules that match their metric's name, by its type: a rule
// that fails the scrape on a series it cannot make counts every series, and
// one that carries on counts them unless its type or its scale cannot
// apply to the metric, or it requires a label. One rule that keeps every
// series is enough, whatever the others do.
func TestWhichSeriesOfAPrometheusTransformCountWhileTheyAreDecoded(t *testing.T) {
	two := 2.0
	required := []model.LabelRule{{Name: "site", Expression: "dc", Required: true}}
	optional := []model.LabelRule{{Name: "site", Expression: "dc"}, {Name: "env", Value: "prod"}}
	every := []model.MetricType{model.GaugeMetricType, model.CounterMetricType, model.UntypedMetricType, model.HistogramMetricType, model.SummaryMetricType}
	plain := every[:3]
	for _, tc := range []struct {
		name string
		rule model.MetricRule
		// counted are the types of metric the rule is sure to keep under
		// log and ignore; under fail it keeps, or fails the scrape on,
		// every one.
		counted []model.MetricType
	}{
		{"a rule that sets nothing", model.MetricRule{}, every},
		{"labels none of which is required", model.MetricRule{Labels: optional}, every},
		{"a type no histogram or summary can take", model.MetricRule{Type: model.GaugeMetricType}, plain},
		{"the type of a counter", model.MetricRule{Type: model.CounterMetricType}, plain},
		{"the type of a histogram", model.MetricRule{Type: model.HistogramMetricType}, []model.MetricType{model.HistogramMetricType}},
		{"the type of a summary", model.MetricRule{Type: model.SummaryMetricType}, []model.MetricType{model.SummaryMetricType}},
		{"a scale", model.MetricRule{Scale: &two}, plain},
		{"a scale and the type of a histogram", model.MetricRule{Scale: &two, Type: model.HistogramMetricType}, nil},
		{"a required label", model.MetricRule{Labels: required}, nil},
		{"a required label and a type", model.MetricRule{Labels: required, Type: model.GaugeMetricType}, nil},
	} {
		for _, mode := range []string{model.ErrorModeLog, model.ErrorModeIgnore, model.ErrorModeFail, ""} {
			rule := tc.rule
			rule.Expression, rule.ErrorMode = "^m", mode
			carriesOn := mode == model.ErrorModeLog || mode == model.ErrorModeIgnore
			c := &model.Collector{Transform: model.TransformConfig{Type: "prometheus"}, Metrics: []model.MetricRule{rule}}
			counts := prometheusCounts(c)
			if all := !carriesOn || len(tc.counted) == len(every); (counts == nil) != all {
				t.Errorf("%s under %q: every series counts is %v, want %v", tc.name, mode, counts == nil, all)
				continue
			}
			for _, typ := range every {
				want := !carriesOn
				for _, counted := range tc.counted {
					want = want || counted == typ
				}
				if got := prometheusRuleKeeps(&rule, typ); got != want {
					t.Errorf("%s under %q: the rule is sure to keep a %s is %v, want %v", tc.name, mode, typ, got, want)
				}
				if counts != nil && counts("m_seconds", typ) != want {
					t.Errorf("%s under %q: a %s m_seconds counts is %v, want %v", tc.name, mode, typ, counts("m_seconds", typ), want)
				}
			}
			// Beside a rule that keeps every series of the metrics it
			// matches, those count, and no other metric the first matches.
			c.Metrics = append(c.Metrics, model.MetricRule{Name: "m_seconds", ErrorMode: mode})
			if counts = prometheusCounts(c); counts != nil {
				for _, typ := range every {
					if !counts("m_seconds", typ) {
						t.Errorf("%s under %q, beside a rule that keeps every m_seconds: a %s m_seconds does not count", tc.name, mode, typ)
					}
					if got, want := counts("m_other", typ), prometheusRuleKeeps(&rule, typ); got != want {
						t.Errorf("%s under %q, beside a rule of another metric: a %s m_other counts is %v, want %v", tc.name, mode, typ, got, want)
					}
				}
			}
		}
	}
	// Without rules nothing fails on a series, and a rule whose expression
	// does not compile leaves everything to the transform, as it did.
	for name, c := range map[string]*model.Collector{
		"no rules":            {Transform: model.TransformConfig{Type: "prometheus", Include: []string{"^m"}}},
		"a broken expression": {Transform: model.TransformConfig{Type: "prometheus"}, Metrics: []model.MetricRule{{Expression: "(", Type: model.GaugeMetricType, ErrorMode: model.ErrorModeLog}}},
	} {
		if prometheusCounts(c) != nil {
			t.Errorf("%s: some series do not count", name)
		}
	}
}
