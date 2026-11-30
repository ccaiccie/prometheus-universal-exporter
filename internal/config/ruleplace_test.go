package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/transform"
)

// saidNow is what the load says of the rule at index of a collector's
// metrics, named name, where it said text before a rule that has no name to
// be named by — name left out, "" or nothing but blanks — was named by its
// place among the collector's rules. Such a rule read `collector "demo"
// metric ""` and, where the name was what it lacked, `collector "demo" has a
// metric without a name`; it reads `collector "demo" metrics rule 2` and
// `collector "demo" metrics rule 2 has no name`. Of a rule that has a name
// nothing is said differently. It is the list of what changed, as the
// differential tests of the rule checks read the checks as they were by.
func saidNow(text, collector, name string, index int) string {
	if at := strings.LastIndex(text, " has invalid label name "); at >= 0 && !strings.Contains(text[at:], "\n") {
		if label, err := strconv.Unquote(text[at+len(" has invalid label name "):]); err == nil {
			text += transform.EscapingAdvice(label)
		}
	}
	if strings.TrimSpace(name) != "" {
		return text
	}
	place := fmt.Sprintf("collector %q metrics rule %d", collector, index+1)
	text = strings.ReplaceAll(text, fmt.Sprintf("collector %q has a metric without a name", collector), place+" has no name")
	return strings.ReplaceAll(text, fmt.Sprintf("collector %q metric %q", collector, name), place)
}

// validateRuleAlone puts a rule through validateMetricRule as the one rule
// of a copy of the collector, and leaves in the rule what the check left
// there, its defaults.
func validateRuleAlone(x *model.Collector, r *model.MetricRule) error {
	alone := *x
	alone.Metrics = []model.MetricRule{*r}
	err := validateMetricRule(&alone, 0)
	*r = alone.Metrics[0]
	return err
}
