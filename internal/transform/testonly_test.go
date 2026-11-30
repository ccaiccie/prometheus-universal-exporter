package transform

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/eenchev/prometheus-universal-exporter/internal/decode"
	"github.com/eenchev/prometheus-universal-exporter/internal/expr"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// transformCSV is transformCSVColumns of rows without columns, for the
// tests.
func transformCSV(ctx context.Context, data any, rules []model.MetricRule, c *model.Collector) (*model.MetricSet, error) {
	return transformCSVColumns(ctx, data, nil, rules, c)
}

// evaluateJQ collects every value a program gives, as runJQ gives them, for
// the tests, which hold evaluateJQOne and runJQ to it. The rules evaluate
// with those two, which keep no list of values.
func evaluateJQ(ctx context.Context, input, root any, expression string) ([]any, error) {
	program, err := expr.CompileJQProgram(expression)
	if err != nil {
		return nil, err
	}
	if value, ok := program.Lookup(input); ok {
		return []any{value}, nil
	}
	iterator := runWithVariables(ctx, program, input, root)
	values := []any{}
	for {
		value, ok := iterator.Next()
		if !ok {
			break
		}
		if executionErr, ok := value.(error); ok {
			return nil, expr.JQRunError(executionErr)
		}
		values = append(values, value)
	}
	return values, nil
}

// pythonRequest is the request line that has a worker run script: the
// response, with its body once, and the data, unless it is the body
// (pythonrequest.go).
func pythonRequest(mode, script string, d *decode.Decoded, r *fetch.HTTPResponse, c *model.Collector) ([]byte, error) {
	return new(pythonEncoder).request(mode, script, d, r, c)
}

// CheckMetricRule is CheckMetricRuleAt of a rule named by its metric name,
// whatever that is, for the tests.
func CheckMetricRule(x *model.Collector, r *model.MetricRule) error {
	return checkMetricRule(x, r, fmt.Sprintf("collector %q metric %q", x.Name, r.Name))
}
