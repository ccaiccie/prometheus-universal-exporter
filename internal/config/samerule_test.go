package config

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/decode"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/transform"
)

// sameRuleAdvice is what the load says of two rules of a collector that are
// the same rule, after their places and what they are rules of.
const sameRuleAdvice = `alike in name, expression, items and labels, each makes every series the other makes, and a scrape that has a series twice fails, as a duplicate metric series; take one of the two out, or tell their series apart by a label, as with a static label that has another value in each`

// sameRuleSaid is that message for the rules at first and second of the
// collector's metrics, which the load counts from 1, the rule being the one
// of them: a rule with a name is a rule of that metric, and a prometheus
// rule without one of the metrics its expression matches.
func sameRuleSaid(collector string, first, second int, rule model.MetricRule) string {
	of := fmt.Sprintf("of metric %q", rule.Name)
	if rule.Name == "" {
		of = fmt.Sprintf("of the metrics that match %q", rule.Expression)
	}
	return fmt.Sprintf("collector %q metrics rule %d and rule %d are the same rule %s: %s", collector, first+1, second+1, of, sameRuleAdvice)
}

// theSameRule says whether two rules of the collector are the same rule,
// by the book, written apart from checkRulesDiffer: alike in name,
// expression, items, time_format and value_map, and with the same labels,
// which is the same values or expressions under each label name, in the
// order they are written under that name; and, for a prometheus rule one of
// whose labels reads a label the rule sets under another name, the same
// labels in the order they are written. Two python rules never are.
func theSameRule(x *model.Collector, a, b model.MetricRule) bool {
	if x.Transform.Type == "python" || a.Name != b.Name || a.Expression != b.Expression || a.Items != b.Items || a.TimeFormat != b.TimeFormat || len(a.ValueMap) != len(b.ValueMap) {
		return false
	}
	for text, value := range a.ValueMap {
		if other, mapped := b.ValueMap[text]; !mapped || other != value {
			return false
		}
	}
	type written struct{ name, value, expression string }
	byName := func(rule model.MetricRule) (map[string][]written, []written) {
		labels, list := map[string][]written{}, []written{}
		for _, label := range rule.Labels {
			labels[label.Name] = append(labels[label.Name], written{label.Name, label.Value, label.Expression})
			list = append(list, written{label.Name, label.Value, label.Expression})
		}
		return labels, list
	}
	labelsA, listA := byName(a)
	labelsB, listB := byName(b)
	if !reflect.DeepEqual(labelsA, labelsB) {
		return false
	}
	if x.Transform.Type == "prometheus" {
		for _, label := range a.Labels {
			if _, sets := labelsA[label.Expression]; sets && label.Expression != "" && label.Expression != label.Name {
				return reflect.DeepEqual(listA, listB)
			}
		}
	}
	return true
}

// seriesOf is what a scrape makes of a body with the collector's rules, as
// they are once the load filled in their defaults: the series, and what
// validating them says, which is what fails a scrape.
func seriesOf(t *testing.T, x *model.Collector, contentType, body string) ([]model.Metric, error) {
	t.Helper()
	response := &fetch.HTTPResponse{StatusCode: 200, Body: []byte(body), Headers: http.Header{"Content-Type": {contentType}}}
	decoded, err := decode.Decode(response, x)
	if err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	set, err := transform.Transform(transform.LeaveRuleLoggingToCaller(context.Background()), decoded, response, x, "python3")
	if err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	if set == nil {
		return nil, nil
	}
	return set.Metrics, set.Validate(x.Limits)
}

// A rule that repeats an earlier one is told of against the first of its
// kind, each copy once, and the rules are compared whatever stands between
// them; rules that differ are not compared with what they differ from.
func TestEachCopyOfARuleIsToldOfAgainstTheFirst(t *testing.T) {
	x := &model.Collector{Name: "node", Transform: model.TransformConfig{Type: "prometheus"}}
	up, load, every := model.MetricRule{Name: "up"}, model.MetricRule{Name: "load", Expression: "^node_load1$"}, model.MetricRule{Expression: "^node_"}
	now := withRules(x, []model.MetricRule{up, load, up, every, load, up, every, {Name: "down"}})
	err := validateMetricRules(nil, now)
	want := strings.Join([]string{sameRuleSaid("node", 0, 2, up), sameRuleSaid("node", 1, 4, load), sameRuleSaid("node", 0, 5, up), sameRuleSaid("node", 3, 6, every)}, "\n")
	var problems model.Problems
	if err == nil || !errors.As(err, &problems) || len(problems) != 4 {
		t.Fatalf("the load says %v", err)
	}
	texts := make([]string, len(problems))
	for i, problem := range problems {
		texts[i] = problem.Error()
	}
	if got := strings.Join(texts, "\n"); got != want {
		t.Errorf("the load says\n%s\nwant\n%s", got, want)
	}
}

// Rules alike in name, expression and items are one rule to the transform's
// report of its rules' failures and to the failure log, logged when either
// has error_mode log (transform.TestTwinRulesAreLoggedWhenEitherHasLog).
// Such rules still load when their labels tell their series apart, and are
// still one rule to the report: with a label of another value in each, a
// csv, a jq and an xpath pair are taken by the load, make the series of
// both, and report one entry with the failures of both, logged for the one
// under log. The same pairs with one label in both are the same rule, and
// are refused.
func TestRulesAlikeButForALabelLoadAndAreOneRuleToTheReport(t *testing.T) {
	for name, tc := range map[string]struct {
		decoder, contentType, body string
		rule                       model.MetricRule
		series                     int
	}{
		"csv":   {"csv", "text/csv", "host,used\nh1,10\nh2,\n", model.MetricRule{Name: "used", Expression: "used", Labels: []model.LabelRule{{Name: "host", Expression: "host"}}}, 2},
		"jq":    {"json", "application/json", `{"queues":[{"name":"a","jobs":null},{"name":"b","jobs":2}]}`, model.MetricRule{Name: "jobs", Items: ".queues[]", Expression: ".jobs", Labels: []model.LabelRule{{Name: "queue", Expression: ".name"}}}, 2},
		"xpath": {"xml", "application/xml", `<disks><disk name="a"><used>1</used></disk><disk name="b"><used></used></disk></disks>`, model.MetricRule{Name: "used", Expression: "//disk/used", Labels: []model.LabelRule{{Name: "disk", Expression: "../@name"}}}, 2},
	} {
		x := &model.Collector{Name: "twins", Decoder: model.DecoderConfig{Type: tc.decoder}, Transform: model.TransformConfig{Type: name}}
		applyLimitDefaults(&x.Limits)
		twin := func(copied, mode string) model.MetricRule {
			rule := tc.rule
			rule.ErrorMode, rule.Labels = mode, append([]model.LabelRule{{Name: "copy", Value: copied}}, tc.rule.Labels...)
			return rule
		}
		alike := withRules(x, []model.MetricRule{twin("1", "ignore"), twin("1", "log")})
		if err := validateMetricRules(nil, alike); err == nil || err.Error() != sameRuleSaid("twins", 0, 1, tc.rule) {
			t.Errorf("%s, the label alike: %v", name, err)
		}
		twins := withRules(x, []model.MetricRule{twin("1", "ignore"), twin("2", "log")})
		if err := validateMetricRules(nil, twins); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		response := &fetch.HTTPResponse{StatusCode: 200, Body: []byte(tc.body), Headers: http.Header{"Content-Type": {tc.contentType}}}
		decoded, err := decode.Decode(response, twins)
		if err != nil {
			t.Fatal(err)
		}
		ctx, report := transform.WithRuleReport(transform.LeaveRuleLoggingToCaller(context.Background()))
		set, err := transform.Transform(ctx, decoded, response, twins, "python3")
		if err != nil || set == nil || len(set.Metrics) != tc.series || set.Validate(twins.Limits) != nil {
			t.Errorf("%s: the twins make %+v, %v", name, set, err)
		}
		if failures := report.Failures(); len(failures) != 1 || failures[0].Metric != tc.rule.Name || failures[0].Expression != tc.rule.Expression || failures[0].Items != tc.rule.Items || failures[0].Failures != 2 || !failures[0].Logged {
			t.Errorf("%s: the report is %+v, want one entry of the rule with the failures of both, logged", name, failures)
		}
	}
}
