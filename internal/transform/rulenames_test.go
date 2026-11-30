package transform

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// patternUnderName is what the load adds to its refusal of a prometheus
// rule's name that is no metric name and reads as a pattern.
const patternUnderName = `; a pattern to match the target's metric names by is a prometheus rule's expression, not its name, so if this is one, write it as expression, in single quotes, and leave name out, or set name to the one name the series it matches are to be exported under`

// notAMetricName is what the load says of a rule's name that is no metric
// name, after the collector and the rule, under name_escaping fail, where
// it is refused: what it said, and, as a scrape says of a response's name
// that is not classic, what would export it.
func notAMetricName(name string) string {
	return fmt.Sprintf(`%q is not a valid Prometheus metric name; use letters, digits, underscores and colons, not starting with a digit, or set the collector's name_escaping to underscores or values to export it escaped`, name)
}

// A prometheus rule picks the target's metrics by its expression, a regular
// expression over their names, and its name is one metric's. A pattern
// written under name — node_.*, ^up$, up|node_load1 — was refused as no
// metric name, with the advice to use letters, digits, underscores and
// colons, which is true and sends the author to spoil a pattern that only
// stands under the wrong key. A name that is no metric name and holds a
// character a regular expression gives a meaning, . * + ? ^ $ | ( ) [ ] { }
// or a backslash, is now told as well that a pattern belongs in expression,
// and what name is beside one. Nothing else reads differently: a name that
// is none for another reason, a name Prometheus reserves, a name that is
// one, and the same names under the seven other transforms, whose rules
// have no pattern to be mistaken for. That is under name_escaping fail,
// written or left out, where a name that is not classic is refused, and is
// told as well what would export it. Under underscores and values a rule's
// name is held to what a scrape holds a name to, so each of these loads,
// under every transform, but one underscores would export beginning with
// "__", which Prometheus reserves.
func TestAPatternUnderAPrometheusRulesNameIsToldItBelongsInExpression(t *testing.T) {
	patterns := []string{"node_.*", "^up$", "up|node_load1", "node_+", "up?", "(up)", "node_[a-z]", "up{1}", `node_\w`, "$", ".", "http.server.duration", `up{job="x"}`, "é.", " .* "}
	others := []string{"bad-name", "node load", "1up", "é", "up,down", "a/b", "up!", "a=b", "@up", "a'b", `a"b`, "a#b", "~up", "a&b", "<up>", "a%b"}
	expressions := map[string]string{"jq": ".v", "yq": ".v", "xpath": "//v", "css": "td.v", "regex": `v=(\d+)`, "csv": "v", "prometheus": "^up$", "python": ""}
	for transformType, expression := range expressions {
		for _, escaping := range []string{"", NameEscapingFail, NameEscapingUnderscores, NameEscapingValues} {
			x := &model.Collector{Name: "node", NameEscaping: escaping, Transform: model.TransformConfig{Type: transformType}}
			said := func(name, expression string) string {
				err := CheckMetricRule(x, &model.MetricRule{Name: name, Expression: expression, Type: model.GaugeMetricType})
				if err == nil {
					return ""
				}
				return err.Error()
			}
			// What the load says of a name that is not classic: under
			// fail that it is none, and under the other two nothing,
			// unless underscores exports it as a reserved name.
			refusal := func(name string) string {
				switch exported := escapeName(name, escaping, true); {
				case escaping == NameEscapingValues || escaping == NameEscapingUnderscores && !strings.HasPrefix(exported, "__"):
					return ""
				case escaping == NameEscapingUnderscores:
					return `collector "node" metric ` + fmt.Sprintf("%q: %q is exported as %q under name_escaping underscores, which starts with \"__\", which Prometheus reserves", name, name, exported)
				}
				return `collector "node" metric ` + fmt.Sprintf("%q: ", name) + notAMetricName(name)
			}
			for _, name := range patterns {
				want := refusal(name)
				if transformType == "prometheus" && want != "" {
					want += patternUnderName
				}
				// With an expression beside it and, where the transform
				// takes a rule of a name alone, without.
				if got := said(name, expression); got != want {
					t.Errorf("%s, name_escaping %q, name %q:\n got %s\nwant %s", transformType, escaping, name, got, want)
				}
				if transformType == "prometheus" && said(name, "") != want {
					t.Errorf("prometheus, name %q without an expression: %s", name, said(name, ""))
				}
			}
			for _, name := range others {
				if got, want := said(name, expression), refusal(name); got != want {
					t.Errorf("%s, name_escaping %q, name %q:\n got %s\nwant %s", transformType, escaping, name, got, want)
				}
			}
			if got, want := said("__up", expression), `collector "node" metric "__up": "__up" starts with "__", which Prometheus reserves`; got != want {
				t.Errorf("%s, a reserved name: %s", transformType, got)
			}
			for _, name := range []string{"up", "node_load1", "job:up:sum", "_", "UP"} {
				if got := said(name, expression); got != "" {
					t.Errorf("%s, name %q: %s", transformType, name, got)
				}
			}
		}
	}
	// It is said beside whatever else the rule is refused for, of the name
	// alone, and to a rule the loader names by its place the same.
	x := &model.Collector{Name: "node", Transform: model.TransformConfig{Type: "prometheus"}, Metrics: []model.MetricRule{{Name: "up"}, {Name: "node_.*", Expression: "(", Items: ".rows[]"}}}
	want := `collector "node" metric "node_.*": ` + notAMetricName("node_.*") + patternUnderName + "\n" +
		`collector "node" metric "node_.*" sets items, which only the jq, yq and css transforms support` + "\n" +
		`collector "node" metric "node_.*" expression "(": `
	for what, err := range map[string]error{"by its name": CheckMetricRule(x, &x.Metrics[1]), "by its place": CheckMetricRuleAt(x, 1)} {
		if problems := problemTexts(err); len(problems) != 3 || !strings.HasPrefix(strings.Join(problems, "\n"), want) {
			t.Errorf("a rule checked %s: %v\nwant three problems, %s...", what, err, want)
		}
	}
}

// problemTexts is the text of each problem of a rule check's error, none
// for a rule the check takes.
func problemTexts(err error) []string {
	if err == nil {
		return nil
	}
	problems := model.Problems{err}
	if several, ok := err.(model.Problems); ok { //nolint:errorlint // a rule check returns the list itself
		problems = several
	}
	texts := make([]string, len(problems))
	for i, problem := range problems {
		texts[i] = problem.Error()
	}
	return texts
}

// The loader names a rule in its messages by the rule's metric name, and a
// rule that has none to be named by — name left out, "" or nothing but
// blanks — by its place among its collector's rules, counted from 1:
// `metric ""` told its author nothing in a collector of thirty rules. A
// name that is no metric name for another reason is quoted as written,
// which finds its rule.
func TestARuleWithoutANameIsNamedByItsPlace(t *testing.T) {
	x := &model.Collector{Name: "node", Metrics: []model.MetricRule{{Name: "up"}, {}, {Name: "  "}, {Name: "\t"}, {Name: "bad-name"}, {Name: " up"}, {Name: ""}}}
	for index, want := range []string{`metric "up"`, "metrics rule 2", "metrics rule 3", "metrics rule 4", `metric "bad-name"`, `metric " up"`, "metrics rule 7"} {
		if got := RuleName(&x.Metrics[index], index); got != want {
			t.Errorf("rule %d is named %s, want %s", index+1, got, want)
		}
		if got := RuleWhere(x, index); got != `collector "node" `+want {
			t.Errorf("rule %d is told of as %s", index+1, got)
		}
	}
}
