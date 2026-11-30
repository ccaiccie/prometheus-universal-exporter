package transform

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/decode"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// rulesPassOn are the names of the series a prometheus collector's rules
// make of the series named, and the failures the rules reported.
func rulesPassOn(t *testing.T, c *model.Collector, names ...string) ([]string, []RuleFailure) {
	t.Helper()
	in := model.MetricSet{}
	for _, name := range names {
		in.Metrics = append(in.Metrics, model.Metric{Name: name, Type: model.GaugeMetricType, Value: 1})
	}
	ctx, report := WithRuleReport(LeaveRuleLoggingToCaller(context.Background()))
	set, err := Transform(ctx, &decode.Decoded{Kind: "prometheus", Data: in}, &fetch.HTTPResponse{StatusCode: 200, Headers: http.Header{}}, c, "python3")
	if err != nil {
		t.Fatal(err)
	}
	made := []string{}
	if set != nil {
		for _, m := range set.Metrics {
			made = append(made, m.Name)
		}
	}
	return made, report.Failures()
}

// blankPattern is what the load says of a prometheus rule's expression of
// nothing but blanks, after the collector and the metric.
func blankPattern(expression string) string {
	return fmt.Sprintf(`expression %q is nothing but blanks; a prometheus rule's expression is a regular expression matched against a metric's name as the target gives it, anywhere in it, so this one matches only the names that hold these blanks: write the pattern that was meant, or, for one that does mean a blank, '[ ]' or '\x20' in single quotes, or leave expression out for the rule to pass on the metric its name names`, expression)
}

// A prometheus rule's expression is a regular expression matched against the
// names of the target's metrics, anywhere in a name. One of nothing but
// blanks compiles, and matches only the names that hold those blanks, which
// a UTF-8 name may: of up, node_load1 and "disk  free" the rule passes on
// the last alone, and of the first two nothing — which, with
// required: false, it does without a word. Written bare it is a slip, as it
// is in transform.include, so the load refuses it, with every blank
// strings.TrimSpace takes off, naming the collector and the metric and
// saying how a pattern that means a blank is written; '[ ]' and '\x20'
// compile and match what the blank matched. An expression written "" is
// the key left out, and the rule then matches the metric of its name.
func TestAPrometheusRulesExpressionOfBlanksIsRefused(t *testing.T) {
	no := false
	rules := func(rule model.MetricRule) *model.Collector {
		rule.ErrorMode = model.ErrorModeLog
		return &model.Collector{Name: "node", Transform: model.TransformConfig{Type: "prometheus"}, Metrics: []model.MetricRule{rule}}
	}
	// What the rule did: it matched the names that hold the blanks, and
	// when no name does, an optional rule said nothing and a required one
	// was missing its value.
	if made, failures := rulesPassOn(t, rules(model.MetricRule{Expression: "  ", Required: &no}), "up", "node_load1", "disk  free"); !slices.Equal(made, []string{"disk  free"}) || len(failures) != 0 {
		t.Fatalf("an expression of two blanks passes on %q, with failures %+v", made, failures)
	}
	if made, failures := rulesPassOn(t, rules(model.MetricRule{Name: "up", Expression: "  ", Required: &no}), "up", "node_load1"); len(made) != 0 || len(failures) != 0 {
		t.Fatalf("an optional rule named up with an expression of two blanks passes on %q, with failures %+v", made, failures)
	}
	if made, failures := rulesPassOn(t, rules(model.MetricRule{Name: "up", Expression: "  "}), "up", "node_load1"); len(made) != 0 || len(failures) != 1 || failures[0].First.Error() != `metric "up" expression "  " matched no metric in the response` {
		t.Fatalf("a required rule named up with an expression of two blanks passes on %q, with failures %+v", made, failures)
	}
	for _, expression := range []string{" ", "  ", "\t", " \t\r\n", "\u00A0", "\u0085", "\u3000 ", "\u2028"} {
		for _, rule := range []model.MetricRule{{Expression: expression}, {Name: "up", Expression: expression}, {Name: "up", Expression: expression, Required: &no}} {
			want := fmt.Sprintf(`collector "node" metric %q %s`, rule.Name, blankPattern(expression))
			c := rules(rule)
			if err := CheckMetricRule(c, &c.Metrics[0]); err == nil || err.Error() != want {
				t.Errorf("%+v: %v\nwant %s", rule, err, want)
			}
		}
	}
	// It is one more of the rule's mistakes, reported beside the others.
	c := rules(model.MetricRule{Name: "bad-name", Expression: " ", ValueMap: map[string]float64{"up": 1}})
	var problems model.Problems
	if err := CheckMetricRule(c, &c.Metrics[0]); !errors.As(err, &problems) || len(problems) != 3 || !strings.HasSuffix(problems[2].Error(), blankPattern(" ")) {
		t.Fatalf("a rule with two other mistakes: %v", err)
	}
	// A blank among other characters is a pattern like any other, the two
	// ways the message gives of writing one match what the blank matched,
	// and without an expression the rule matches the metric of its name.
	names := []string{"up", "disk free", "disk  free", "disk\tfree"}
	for name, test := range map[string]struct {
		rule model.MetricRule
		want []string
	}{
		"'[ ]'":        {model.MetricRule{Expression: "[ ]"}, []string{"disk free", "disk  free"}},
		`'\x20'`:       {model.MetricRule{Expression: `\x20`}, []string{"disk free", "disk  free"}},
		`'\x20{2}'`:    {model.MetricRule{Expression: `\x20{2}`}, []string{"disk  free"}},
		"'k f'":        {model.MetricRule{Expression: "k f"}, []string{"disk free"}},
		"' free'":      {model.MetricRule{Expression: " free"}, []string{"disk free", "disk  free"}},
		`'\s'`:         {model.MetricRule{Expression: `\s`}, []string{"disk free", "disk  free", "disk\tfree"}},
		"a name alone": {model.MetricRule{Name: "up"}, []string{"up"}},
		"U+200B":       {model.MetricRule{Expression: "\u200B", Required: &no}, []string{}},
		"U+FEFF":       {model.MetricRule{Expression: "\uFEFF", Required: &no}, []string{}},
	} {
		c := rules(test.rule)
		if err := CheckMetricRule(c, &c.Metrics[0]); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if made, failures := rulesPassOn(t, c, names...); !slices.Equal(made, test.want) || len(failures) != 0 {
			t.Errorf("%s passes on %q with failures %+v, want %q", name, made, failures, test.want)
		}
	}
	// Under every other transform an expression of blanks is none in the
	// transform's language, where there is one to compile, as it was; the
	// loader refuses such a rule before this as one that has no expression
	// (config.validateMetricRule).
	for transform, message := range map[string]string{
		"jq": `collector "node" metric "v" expression "  ": `, "yq": `collector "node" metric "v" expression "  ": `, "css": `collector "node" metric "v" CSS selector "  ": `,
		"xpath": `collector "node" metric "v" XPath "  ": `, "regex": `collector "node" metric "v" regex "  " has no capture group`, "csv": "", "python": "",
	} {
		c := &model.Collector{Name: "node", Transform: model.TransformConfig{Type: transform}, Metrics: []model.MetricRule{{Name: "v", Expression: "  "}}}
		err := CheckMetricRule(c, &c.Metrics[0])
		if message == "" && err != nil || message != "" && (err == nil || !strings.HasPrefix(err.Error(), message)) || err != nil && strings.Contains(err.Error(), "nothing but blanks") {
			t.Errorf("%s: %v, want %q", transform, err, message)
		}
	}
}
