package transform

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// limits.max_metrics bounds the series a scrape may produce, and so also
// the memory a scrape takes. Every transform stops at the first series past
// the limit, with the error MetricSet.Validate gives a set that is too large
// (model.MetricCountError). It does not build every series the response
// describes and count them afterwards. A 10 MiB body of "1\n" read with the
// regex (\d+) is five million series, several gigabytes of them, before a
// later count could refuse it.
//
// The limit travels in the Transform's context with the count of series
// made so far, so it spans every rule of the collector, as the limit does.
// So does limits.max_series_per_metric, which bounds the series of one name:
// the count of each name says, when the scrape fails, which metric made the
// most, as the one that made the series past the limit need not be it.

type seriesBudgetKey struct{}

// seriesBudget is how many series a Transform may still make, in all and
// of one name, and how many it made of each name.
type seriesBudget struct {
	limit, made int
	perMetric   int
	byName      map[string]int
}

// withSeriesBudget returns a context whose transforms may make at most limit
// series, and perMetric of one name; none or a negative limit means no
// bound.
func withSeriesBudget(ctx context.Context, limit, perMetric int) context.Context {
	if limit <= 0 && perMetric <= 0 {
		return ctx
	}
	if limit <= 0 {
		limit = math.MaxInt
	}
	return context.WithValue(ctx, seriesBudgetKey{}, &seriesBudget{limit: limit, perMetric: perMetric, byName: map[string]int{}})
}

// takeSeries counts one more series of name, and fails once a count is
// past its limit. A transform calls it before it adds a series, and stops on
// its error.
func takeSeries(ctx context.Context, name string) error {
	budget, ok := ctx.Value(seriesBudgetKey{}).(*seriesBudget)
	if !ok {
		return nil
	}
	budget.made++
	if budget.made > budget.limit {
		return budget.overError(name)
	}
	return budget.named(name)
}

// named counts one series of name against limits.max_series_per_metric.
func (b *seriesBudget) named(name string) error {
	b.byName[name]++
	if n := b.byName[name]; b.perMetric > 0 && n > b.perMetric {
		return model.MarkError(model.Errorf("metric %q has %d series, more than limits.max_series_per_metric %d", name, model.Size(n), b.perMetric), model.ErrLimitExceeded)
	}
	return nil
}

// overError is the failure of a scrape past limits.max_metrics, naming the
// metric that made the most series, name's one past the limit counted.
func (b *seriesBudget) overError(name string) error {
	if name != "" {
		b.byName[name]++
	}
	most, count := "", 0
	for n, c := range b.byName {
		if c > count || c == count && n < most {
			most, count = n, c
		}
	}
	err := model.MetricCountError(b.made, b.limit)
	if most == "" {
		return err
	}
	return fmt.Errorf("%w; metric %q made %d of them, the most", err, most, count)
}

// addSeries adds to out what a metric rule read of one value and its labels:
// an observation of the rule's histogram, or a series of the rule's own,
// counted against the scrape's limit (takeSeries).
func addSeries(ctx context.Context, out *model.MetricSet, rule *model.MetricRule, value float64, labels map[string]string) error {
	if rule.Histogram != nil {
		return observeValue(ctx, out, rule, value, labels)
	}
	if err := takeSeries(ctx, rule.Name); err != nil {
		return err
	}
	out.Metrics = append(out.Metrics, model.Metric{Name: rule.Name, Help: rule.Description, Type: rule.Type, Value: value, Labels: labels})
	return nil
}

// takeSeriesOf counts the series of metrics at once, as takeSeries does
// one each, and charge more of no name: a python answer counted before what
// it emitted is read into series.
func takeSeriesOf(ctx context.Context, metrics []model.Metric, charge int) error {
	budget, ok := ctx.Value(seriesBudgetKey{}).(*seriesBudget)
	if !ok {
		return nil
	}
	n := len(metrics) + charge
	if budget.made+n > budget.limit {
		// The series up to the first past the limit are counted by name,
		// as one at a time would have counted them, so the error names the
		// metric that made the most.
		for _, m := range metrics[:min(len(metrics), budget.limit-budget.made+1)] {
			budget.byName[m.Name]++
		}
		budget.made = budget.limit + 1
		return budget.overError("")
	}
	budget.made += n
	return countNames(ctx, metrics)
}

// countNames counts metrics against limits.max_series_per_metric alone, of
// series limits.max_metrics counted already.
func countNames(ctx context.Context, metrics []model.Metric) error {
	budget, ok := ctx.Value(seriesBudgetKey{}).(*seriesBudget)
	if !ok {
		return nil
	}
	for _, m := range metrics {
		if err := budget.named(m.Name); err != nil {
			return err
		}
	}
	return nil
}

// releaseSeries gives back n series of name taken for a rule that then
// dropped them.
func releaseSeries(ctx context.Context, name string, n int) {
	if budget, ok := ctx.Value(seriesBudgetKey{}).(*seriesBudget); ok {
		budget.made -= n
		budget.byName[name] -= n
	}
}

// seriesRoom is how many more series the context's budget allows, or -1 when
// there is no bound.
func seriesRoom(ctx context.Context) int {
	budget, ok := ctx.Value(seriesBudgetKey{}).(*seriesBudget)
	if !ok {
		return -1
	}
	return max(budget.limit-budget.made, 0)
}

// growSeries makes room in metrics for the series of n more things a rule is
// about to read (items, rows, nodes, matches, a response's own series), each
// of which makes at most one series. The slice is then allocated once, at
// its final size. Growing from nothing would copy every series made so far
// each time it fills, and allocate several times what it ends up holding.
// The room never exceeds what limits.max_metrics still leaves, since a
// transform stops at the first series past that. A response that describes
// more series than the limit allows gets no more memory than the limit does.
func growSeries(ctx context.Context, metrics []model.Metric, n int) []model.Metric {
	if room := seriesRoom(ctx); room >= 0 && room < n {
		n = room
	}
	return slices.Grow(metrics, n)
}

// noSeriesIsNil gives a set that holds no series no slice of them either, as
// a transform that never added one always left it, whatever room was made.
func noSeriesIsNil(set *model.MetricSet) *model.MetricSet {
	if len(set.Metrics) == 0 {
		set.Metrics = nil
	}
	return set
}
