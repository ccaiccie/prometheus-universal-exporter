package transform

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/eenchev/prometheus-universal-exporter/internal/expr"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The prometheus transform: series read from an exposition, kept, renamed,
// retyped, scaled and relabelled by the rules that match their names.

// prometheusRuleUnmatched words the missing value of a prometheus rule that
// matched no series: by its expression when it has one, and by its name,
// which is then what it matches, when it has not.
func prometheusRuleUnmatched(rule model.MetricRule) error {
	switch {
	case rule.Expression == "":
		return fmt.Errorf("metric %q is not in the response", rule.Name)
	case rule.Name == "":
		return fmt.Errorf("expression %q matched no metric in the response", rule.Expression)
	}
	return fmt.Errorf("metric %q expression %q matched no metric in the response", rule.Name, rule.Expression)
}

// applyPrometheusTransform makes the collector's series of the series a
// prometheus response was decoded into, copying of them only what it
// changes. borrowed says the set's series are the decoded ones themselves
// (transformMetrics).
//
// A series is a struct of several words and a map of labels, and a scrape of
// a node_exporter is thousands of them, so what is not copied is most of
// what this transform would otherwise cost:
//
//   - without rules, include, exclude or rename, every series passes as it
//     is. When the collector also sets nothing that Transform applies to its
//     output afterwards (passesThrough), the decoded slice itself is
//     handed on; otherwise the series are copied into a slice of their own,
//     once, at its final size;
//   - a series a rule gives no label keeps the label map it was decoded
//     with, shared with the decoded series and with every other rule's copy
//     of it. That is safe because nothing after this writes into a label
//     map it did not make: SanitizeUTF8, mapLabelValues, truncateLabels and
//     escapeNames copy a series' labels before they change one,
//     applyCollectorLabels gives every series a new map, and what is done
//     with a transform's output beyond Transform (the cache, a static
//     target's labels, a directory's file label, OTLP's queue) copies the
//     series it keeps or changes;
//   - the slice the series are gathered in is made once, for as many series
//     as the response has or the room limits.max_metrics leaves, whichever
//     is less (growSeries), instead of growing from nothing.
func applyPrometheusTransform(ctx context.Context, in model.MetricSet, c *model.Collector, t model.TransformConfig, rules []model.MetricRule) (set *model.MetricSet, borrowed bool, err error) {
	if len(rules) > 0 {
		out := model.MetricSet{}
		// Each rule's pattern is compiled once, not once per series; a rule
		// whose pattern does not compile is left without one.
		patterns := make([]*regexp.Regexp, len(rules))
		for i, rule := range rules {
			pattern := rule.Expression
			if pattern == "" {
				pattern = "^" + regexp.QuoteMeta(rule.Name) + "$"
			}
			re, err := expr.CompileRegex(pattern)
			if err != nil {
				if handleMetricError(ctx, c, rule, err) {
					continue
				}
				return nil, false, ruleFailure(c, rule, fmt.Errorf("metric %q expression: %w", rule.Name, err))
			}
			patterns[i] = re
		}
		matched := make([]bool, len(rules))
		cuts := labelCutsOf(ctx)
		// The decoder kept only the series a rule's name or pattern can
		// match (decode.Decode), so nearly every one of them becomes a
		// series here.
		out.Metrics = growSeries(ctx, out.Metrics, len(in.Metrics))
		for s := range in.Metrics {
			source := &in.Metrics[s]
			for i := range rules {
				rule := &rules[i]
				if patterns[i] == nil || !patterns[i].MatchString(source.Name) {
					continue
				}
				matched[i] = true
				metric := *source
				if rule.Name != "" {
					metric.Name = rule.Name
				}
				if rule.Description != "" {
					metric.Help = rule.Description
				}
				if rule.Type != "" && rule.Type != metric.Type {
					// A histogram's or summary's type is its shape: it
					// cannot be exported as another, nor another as one.
					if metric.Histogram != nil || metric.Summary != nil || rule.Type == model.HistogramMetricType || rule.Type == model.SummaryMetricType {
						err := fmt.Errorf("metric %q type %s cannot apply to %s, a %s: a histogram or summary keeps its own type, and no other series can become one", rule.Name, rule.Type, source.Name, source.Type)
						if handleMetricError(ctx, c, *rule, err) {
							continue
						}
						return nil, false, ruleFailure(c, *rule, err)
					}
					metric.Type = rule.Type
				}
				if rule.Scale != nil {
					if metric.Histogram != nil || metric.Summary != nil {
						err := fmt.Errorf("metric %q scale cannot apply to %s, a %s: its buckets and quantiles are bounds as well as counts", rule.Name, source.Name, source.Type)
						if handleMetricError(ctx, c, *rule, err) {
							continue
						}
						return nil, false, ruleFailure(c, *rule, err)
					}
					metric.Value = scaled(*rule, metric.Value)
					// The target's exemplar was of the value as it wrote it,
					// and its unit, and an info's or a stateset's type, are
					// of that value too.
					metric.Exemplar, metric.OpenMetrics = nil, nil
				}
				switch {
				case len(rule.Labels) > 0:
					// The series gets labels of its own, with room for the
					// rule's: the rule adds and removes them, and another
					// rule may match the same source metric.
					metric.Labels = make(map[string]string, len(source.Labels)+len(rule.Labels))
					for name, value := range source.Labels {
						metric.Labels[name] = value
					}
				case source.Labels == nil:
					// Never nil, as the labels of a rule's series never
					// were.
					metric.Labels = map[string]string{}
				}
				for _, label := range rule.Labels {
					if label.Static() {
						metric.Labels[label.Name] = label.Value
					} else if value, ok := metric.Labels[label.Expression]; ok {
						metric.Labels[label.Name] = value
					}
					// A rule without a name keeps each series' own name, which
					// truncateLabels cannot look it up by, so its labels are cut
					// here. But a label that a value map maps is cut after it is
					// mapped, whatever the rule (labelCuts).
					if label.Truncate && c.Limits.MaxLabelValueLength > 0 && !cuts.later(metric.Name, label.Name) {
						if value, ok := metric.Labels[label.Name]; ok {
							setTruncated(metric.Labels, label.Name, value, c.Limits.MaxLabelValueLength)
						}
					}
				}
				if len(rule.Labels) > 0 {
					if missing := missingRequiredLabel(*rule, metric.Labels); missing != nil {
						if handleMetricError(ctx, c, *rule, missing) {
							continue
						}
						return nil, false, ruleFailure(c, *rule, missing)
					}
				}
				if err := takeSeries(ctx); err != nil {
					return nil, false, err
				}
				if cuts != nil && rule.Name == "" {
					cuts.note(len(out.Metrics), rule, metric.Name)
				}
				out.Metrics = append(out.Metrics, metric)
			}
		}
		// A rule that matched no series' name has no value, like a regex that
		// matched no text. A required rule is missing its value, and its error
		// mode decides, instead of the scrape passing without the metric it
		// was written for.
		for i, rule := range rules {
			if patterns[i] == nil || matched[i] || !requiredRule(rule, c) {
				continue
			}
			missing := model.MarkError(prometheusRuleUnmatched(rule), model.ErrMissingValue)
			if handleMetricError(ctx, c, rule, missing) {
				continue
			}
			return nil, false, ruleFailure(c, rule, missing)
		}
		return noSeriesIsNil(&out), false, nil
	}
	if len(t.Include) == 0 && len(t.Exclude) == 0 && len(t.Rename) == 0 {
		// Counted at once, with the error the first series past the limit
		// would have had.
		if err := takeSeriesN(ctx, len(in.Metrics)); err != nil {
			return nil, false, err
		}
		switch {
		case len(in.Metrics) == 0:
			return &model.MetricSet{}, false, nil
		case passesThrough(c):
			return &model.MetricSet{Metrics: in.Metrics}, true, nil
		}
		return &model.MetricSet{Metrics: slices.Clone(in.Metrics)}, false, nil
	}
	out := model.MetricSet{}
	includes := make([]*regexp.Regexp, 0, len(t.Include))
	for _, expression := range t.Include {
		re, err := expr.CompileRegex(expression)
		if err != nil {
			return nil, false, err
		}
		includes = append(includes, re)
	}
	excludes := make([]*regexp.Regexp, 0, len(t.Exclude))
	for _, expression := range t.Exclude {
		re, err := expr.CompileRegex(expression)
		if err != nil {
			return nil, false, err
		}
		excludes = append(excludes, re)
	}
	// The decoder kept only the series include and exclude pass
	// (decode.Decode), so nearly every one of them is a series here.
	out.Metrics = growSeries(ctx, out.Metrics, len(in.Metrics))
	for i := range in.Metrics {
		name := in.Metrics[i].Name
		included := len(includes) == 0
		for _, expression := range includes {
			if expression.MatchString(name) {
				included = true
			}
		}
		for _, expression := range excludes {
			if expression.MatchString(name) {
				included = false
			}
		}
		if !included {
			continue
		}
		if err := takeSeries(ctx); err != nil {
			return nil, false, err
		}
		out.Metrics = append(out.Metrics, in.Metrics[i])
		if renamed, ok := t.Rename[name]; ok {
			out.Metrics[len(out.Metrics)-1].Name = renamed
		}
	}
	return noSeriesIsNil(&out), false, nil
}

// passesThrough reports whether Transform leaves the series of a
// prometheus pass-through as they were decoded, so they need no copy:
// nothing Transform applies to a transform's output writes to them. A
// prefix and an escaped name change a series' name. transform.labels,
// remove_labels and rename_labels give it another label map. Label value
// maps and truncation belong to rules, and a pass-through has none. A
// repair of invalid UTF-8, which only reading the series reveals,
// Transform makes in a copy.
func passesThrough(c *model.Collector) bool {
	t := c.Transform
	return c.MetricsPrefix == "" &&
		(c.NameEscaping == "" || c.NameEscaping == NameEscapingFail) &&
		len(t.Labels) == 0 && len(t.RemoveLabels) == 0 && len(t.RenameLabels) == 0
}
