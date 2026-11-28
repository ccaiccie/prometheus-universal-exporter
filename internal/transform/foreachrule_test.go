package transform

import (
	"context"
	"errors"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The loop the transforms share hands a rule's problem to its error mode:
// under log and ignore the next rule follows, under fail the scrape fails
// with the rule's failure, its own failure text where the step gave one;
// and any other error ends the loop as it is, its rule's mode unasked.
func TestForEachRuleLeavesARulesProblemToItsErrorMode(t *testing.T) {
	c := &model.Collector{Name: "c"}
	rules := []model.MetricRule{{Name: "a", ErrorMode: model.ErrorModeIgnore}, {Name: "b", ErrorMode: model.ErrorModeLog}, {Name: "c", ErrorMode: model.ErrorModeFail}, {Name: "d"}}
	var ran []string
	err := forEachRule(context.Background(), c, rules, func(rule model.MetricRule) error {
		ran = append(ran, rule.Name)
		if rule.Name == "c" {
			return &ruleProblem{err: errors.New("no value"), failure: errors.New("metric \"c\": no value")}
		}
		return problem(errors.New("no value"))
	})
	var failure *MetricFailure
	if !errors.As(err, &failure) || failure.Metric != "c" || failure.Err.Error() != `metric "c": no value` || len(ran) != 3 {
		t.Fatalf("ran %v, then %v", ran, err)
	}
	deadline := errors.New("the scrape's deadline")
	ran = nil
	if err := forEachRule(context.Background(), c, rules, func(rule model.MetricRule) error {
		ran = append(ran, rule.Name)
		return deadline
	}); !errors.Is(err, deadline) || len(ran) != 1 {
		t.Errorf("ran %v, then %v", ran, err)
	}
}
