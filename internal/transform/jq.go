package transform

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/expr"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/itchyny/gojq"
)

// The jq and yq transforms: rules evaluated by gojq over the decoded
// document, per metric or per item, with the response variables and the
// scrape clock a program may read.

// transformJQ makes the series of each rule in turn, every rule adding its
// own to the one set: a rule's series are not gathered apart and copied in.
// Rules that read the same items share one evaluation of them (jqSharing).
func transformJQ(ctx context.Context, data any, rules []model.MetricRule, c *model.Collector) (*model.MetricSet, error) {
	out := &model.MetricSet{}
	var sharing jqSharing
	told := jqToldOf(ctx)
	for i, rule := range rules {
		var err error
		told.at(RuleName(&rules[i], i))
		if rule.Items != "" {
			err = transformJQItems(ctx, out, data, rule, c, &sharing, rules[i+1:])
		} else {
			err = transformJQValues(ctx, out, data, rule, c)
		}
		if err != nil {
			return nil, err
		}
	}
	return noSeriesIsNil(out), nil
}

// transformJQValues evaluates a rule without items. Its expression is read
// against the whole document, and every value it gives is a series. Each
// label expression is also read against the whole document, and its values
// are paired with the series by position (jqLabel).
//
// Values are taken one at a time, as the program produces them, and a
// series' labels are made together with the series. So a scrape past
// limits.max_metrics stops at the first series too many, as a rule with
// items does, instead of first collecting every value and its labels.
//
// Failures are of two kinds. The one reported is the same as if every value
// and every label had been read before the first series was made.
//   - The rule fails as a whole when its expression fails at any of its
//     values, or a label cannot be read or paired (wholeProblem). No series
//     of it is exported (those made so far are dropped), and there is one
//     failure: the expression's or the label's.
//   - A single value fails: it is missing, it is not a number, or its series
//     lacks a required label. Under log and ignore the rule carries on
//     without that series.
//
// Because values are taken one at a time, a failing value is met before it
// is known whether the rule fails as a whole later on. So single-value
// failures are held until that is known. When the rule fails as a whole
// they are not counted beside it. Under fail, the first of them is the
// scrape's failure only when nothing fails the rule as a whole. Finding that
// out reads and counts the rest of what the expressions give, keeping none.
func transformJQValues(ctx context.Context, out *model.MetricSet, data any, rule model.MetricRule, c *model.Collector) error {
	// fail applies the rule's error mode to err, which the scrape's failure
	// words as failure: nil means carry on without the rule.
	fail := func(err, failure error) error {
		if handleMetricError(ctx, c, rule, err) {
			return nil
		}
		return ruleFailure(c, rule, failure)
	}
	values, err := runJQ(ctx, data, data, rule.Expression)
	var value any
	var more bool
	if err == nil {
		// The first value is asked for before any label is read, so an
		// expression that fails outright is reported before its labels.
		value, more, err = values.next()
	}
	if err != nil {
		return fail(err, fmt.Errorf("metric %q expression: %w", rule.Name, err))
	}
	labels, started := newJQLabels(ctx, data, rule.Labels)
	// The rule's series are those of out from start on, and held the
	// failures of single values it carried on without, which are the
	// rule's to report unless it fails as a whole.
	start := len(out.Metrics)
	var held heldFailures
	defer func() { held.report(ctx, c, rule) }()
	// whole fails the rule as a whole, of its expression or of its labels:
	// the series it made are given back and nothing else is counted.
	whole := func(part string, err error) error {
		releaseSeries(ctx, len(out.Metrics)-start)
		out.Metrics = out.Metrics[:start]
		held = heldFailures{}
		return fail(err, fmt.Errorf("metric %q %s: %w", rule.Name, part, err))
	}
	// count is how many of the rule's values were taken so far.
	count := 0
	if !started {
		if more {
			count = 1
		}
		return whole(wholeProblem(values, labels, count))
	}
	if !more {
		if part, err := wholeProblem(values, labels, count); err != nil {
			return whole(part, err)
		}
		// A histogram rule's expression that gives no value is an empty
		// list, which a histogram counts as nothing.
		if rule.Histogram != nil {
			return emptyHistogram(ctx, out, &rule)
		}
		if requiredRule(rule, c) {
			missing := model.MarkError(fmt.Errorf("metric %q value is missing", rule.Name), model.ErrMissingValue)
			return fail(missing, missing)
		}
		return nil
	}
	// single is the failure of one value: held while the rule carries on,
	// and otherwise the scrape's, unless the rule fails as a whole.
	single := func(err, failure error) error {
		carriesOn := rule.ErrorMode == model.ErrorModeIgnore || rule.ErrorMode == model.ErrorModeLog
		if carriesOn && ctx.Err() == nil {
			held.add(err)
			return nil
		}
		if part, err := wholeProblem(values, labels, count); err != nil {
			return whole(part, err)
		}
		return fail(err, failure)
	}
	// labels_from is read of the whole document, once: its object's keys
	// are labels of every series, as a label of one value is. A failure is
	// the rule's, before any series is made.
	var from map[string]string
	if rule.LabelsFrom != "" {
		from = map[string]string{}
		if err := labelsFrom(ctx, from, data, data, rule.LabelsFrom); err != nil {
			err = model.Errorf("metric %q labels_from %w", rule.Name, err)
			return fail(err, err)
		}
	}
	paired := make([]jqPaired, len(labels))
	for ; more; value, more, err = values.next() {
		count++
		for i := range labels {
			var ok bool
			if paired[i], ok = labels[i].pair(count - 1); !ok {
				// The label ran out, failed, or gave what is no label.
				return whole(wholeProblem(values, labels, count))
			}
		}
		if blankValue(value) {
			if requiredRule(rule, c) {
				missing := model.MarkError(fmt.Errorf("metric %q value is missing", rule.Name), model.ErrMissingValue)
				if failure := single(missing, missing); failure != nil {
					return failure
				}
			}
			continue
		}
		n, err := ruleValue(rule, value)
		if err != nil {
			if failure := single(err, fmt.Errorf("metric %q: %w", rule.Name, err)); failure != nil {
				return failure
			}
			continue
		}
		series := make(map[string]string, len(labels)+len(from))
		maps.Copy(series, from)
		for i := range labels {
			labels[i].set(series, paired[i])
		}
		if missing := missingRequiredLabel(rule, series); missing != nil {
			if failure := single(missing, missing); failure != nil {
				return failure
			}
			continue
		}
		if rule.Histogram != nil {
			if err := observeValue(ctx, out, &rule, n, series); err != nil {
				return err
			}
			continue
		}
		if err := takeSeries(ctx); err != nil {
			return err
		}
		out.Metrics = append(out.Metrics, model.Metric{Name: rule.Name, Help: rule.Description, Type: rule.Type, Value: n, Labels: series})
	}
	if err != nil {
		return whole("expression", err)
	}
	// A label with values left over was not one per series, and one that
	// fails after its last paired value fails all the same.
	if part, err := wholeProblem(values, labels, count); err != nil {
		return whole(part, err)
	}
	return nil
}

// heldFailures are the failures of single values of a rule without items
// that the rule carried on without. It keeps the first, the count, and how
// many were missing values, which is what a rule's failures are counted and
// logged by.
type heldFailures struct {
	first          error
	count, missing uint64
}

func (h *heldFailures) add(err error) {
	if h.count == 0 {
		h.first = err
	}
	h.count++
	if errors.Is(err, model.ErrMissingValue) {
		h.missing++
	}
}

// report counts the held failures against the rule, as handleMetricError
// counts one: gathered for the scrape's one line and its RuleReport, or,
// with nothing gathering them, logged here under log.
func (h *heldFailures) report(ctx context.Context, c *model.Collector, rule model.MetricRule) {
	if h.count == 0 {
		return
	}
	logged := rule.ErrorMode == model.ErrorModeLog
	if failures, gathering := ctx.Value(ruleFailuresKey{}).(*ruleFailures); gathering {
		failures.addCounted(rule, h.first, h.count, h.missing, logged)
	} else if logged {
		logRuleFailure(ctx, c, rule, h.first, h.count)
	}
}

// wholeProblem is what fails a rule without items as a whole, if anything,
// and part is which part of the rule failed. The result is what would be
// reported if the expression and then each label were read to their end
// before any series was made. In order, that is:
//   - the expression failing at any of its values;
//   - the first label, in the rule's order, that fails at any of its values,
//     gives a different number of values than there are series, or gives a
//     value that is not usable as a label.
//
// count is how many of the rule's values were taken so far. The rest of
// them, and of each label's, are read here and counted, none kept.
func wholeProblem(values *jqValues, labels []jqLabel, count int) (part string, problem error) {
	series := count + values.rest()
	if values.err != nil {
		return "expression", values.err
	}
	for i := range labels {
		if err := labels[i].problem(series); err != nil {
			return "labels", err
		}
	}
	return "", nil
}

// jqLabel is a label of a jq rule without items. Its expression is read
// against the whole document. No value leaves the label off every series.
// One value applies to all of them. Several values are paired with the
// series by position, each taken when its series is reached. Any other
// count than one per series means some values landed on the wrong series,
// so the metric fails instead of being exported mislabelled. items
// evaluates labels per element, which cannot drift.
type jqLabel struct {
	name string
	// text is the label's value on every series, when all has it: a static
	// label's, or the one value its expression gave.
	text string
	all  bool
	// values is the rest of what the expression gives, when it gave more
	// than one value: the first two, read to tell, are in head, and taken
	// counts those read so far, one for each series reached.
	values *jqValues
	head   [2]any
	taken  int
	// failed is why the label cannot be read: its expression failed, or its
	// one value is not usable as a label. noText is the first of its paired
	// values that is not usable as a label. It fails the rule only if the
	// label reads to its end and pairs (problem).
	failed, noText error
}

// jqPaired is the value a paired label has for one series, as text; has is
// false for a null, which leaves the label off.
type jqPaired struct {
	text string
	has  bool
}

// newJQLabels starts the labels of a rule. Of each expression it reads only
// the two values that tell which kind of label it is. started is false when
// a label could not be started. That label is the last one returned, with
// the reason (failed). The labels after it are not read, since the rule
// fails because of it or of one before it (wholeProblem).
func newJQLabels(ctx context.Context, data any, rules []model.LabelRule) (labels []jqLabel, started bool) {
	labels = make([]jqLabel, 0, len(rules))
	for _, rule := range rules {
		labels = append(labels, jqLabel{name: rule.Name})
		label := &labels[len(labels)-1]
		if rule.Static() {
			label.text, label.all = rule.Value, true
			continue
		}
		values, err := runJQ(ctx, data, data, rule.Expression)
		if err != nil {
			label.failed = fmt.Errorf("label %q: %w", rule.Name, err)
			return labels, false
		}
		var have int
		for ; have < len(label.head); have++ {
			value, ok, err := values.next()
			if err != nil {
				label.failed = fmt.Errorf("label %q: %w", rule.Name, err)
				return labels, false
			}
			if !ok {
				break
			}
			label.head[have] = value
		}
		switch {
		case have == len(label.head):
			label.values = values
		case have == 1 && label.head[0] != nil:
			text, err := labelText(label.head[0])
			if err != nil {
				label.failed = fmt.Errorf("label %q %w", rule.Name, err)
				return labels, false
			}
			label.text, label.all = text, true
		}
	}
	return labels, true
}

// take reads the next of a paired label's values; ok is false when they
// have run out, or the expression failed, which failed then says.
func (l *jqLabel) take() (value any, ok bool) {
	if l.taken < len(l.head) {
		value, ok = l.head[l.taken], true
	} else {
		var err error
		if value, ok, err = l.values.next(); err != nil {
			l.failed = fmt.Errorf("label %q: %w", l.name, err)
			return nil, false
		}
	}
	if ok {
		l.taken++
	}
	return value, ok
}

// pair takes the label's value for the series at index, when its values are
// paired by position. ok is false when the label fails the rule: its values
// have run out, its expression failed, or the value is not usable as a
// label. A label with one value, or none, has nothing to take.
func (l *jqLabel) pair(index int) (paired jqPaired, ok bool) {
	if l.values == nil {
		return jqPaired{}, true
	}
	value, ok := l.take()
	if !ok || value == nil {
		return jqPaired{}, ok
	}
	text, err := labelText(value)
	if err != nil {
		l.noText = model.Errorf("label %q value %d %w", l.name, model.Position(index), err)
		return jqPaired{}, false
	}
	return jqPaired{text: text, has: true}, true
}

// problem returns why this label fails the rule, given how many series the
// rule's values make, or nil. It reads the label's values to their end. A
// failed expression comes first, wherever it failed, then a count that does
// not pair, then the first value paired with a series that is not usable
// as a label. Without series there is nothing to pair or to label.
func (l *jqLabel) problem(series int) error {
	if l.failed != nil || l.values == nil {
		return l.failed
	}
	for {
		value, ok := l.take()
		if !ok {
			break
		}
		if value != nil && l.taken <= series && l.noText == nil {
			if _, err := labelText(value); err != nil {
				l.noText = model.Errorf("label %q value %d %w", l.name, model.Position(l.taken-1), err)
			}
		}
	}
	switch {
	case l.failed != nil:
		return l.failed
	case series == 0:
		return nil
	case l.taken != series:
		return model.Errorf("label %q gave %d values for %d series, so they cannot be paired; give one value, or one per series, or set items to evaluate labels per element", l.name, model.Size(l.taken), model.Size(series))
	}
	return l.noText
}

// set puts the label on a series whose labels are being made: its one
// value, or paired, the value pair took for it; a null leaves it off.
func (l *jqLabel) set(series map[string]string, paired jqPaired) {
	switch {
	case l.all:
		series[l.name] = l.text
	case paired.has:
		series[l.name] = paired.text
	}
}

// transformJQItems evaluates a rule item by item. items selects the things
// the metric is about — components, rows, workers — and the value and every
// label are evaluated against one item at a time, so they cannot drift apart
// the way parallel streams can when one of them skips an element. Each
// expression sees the item as its input and the whole document as $root.
//
// For one item, the value expression must produce at most one value and each
// label expression at most one; more is an error, since there would be no
// telling which belongs to the series. A missing or null value is a missing
// metric for that item, handled by required and error_mode like any other; a
// missing or null label leaves the label off.
func transformJQItems(ctx context.Context, out *model.MetricSet, data any, rule model.MetricRule, c *model.Collector, sharing *jqSharing, later []model.MetricRule) error {
	fail := func(err error) (bool, error) {
		if handleMetricError(ctx, c, rule, err) {
			return true, nil
		}
		return false, ruleFailure(c, rule, err)
	}
	program, err := expr.CompileJQProgram(rule.Items)
	if err != nil {
		_, failure := fail(fmt.Errorf("metric %q items: %w", rule.Name, err))
		return failure
	}
	// The items are taken one at a time, as the program produces them, so
	// a scrape past limits.max_metrics stops at the first series too many
	// rather than after collecting every item.
	// A rule after one with the same items reads what that rule's program
	// gave instead of running the program again (jqSharing).
	items := sharing.items(ctx, rule.Items, later)
	if items.kept == nil {
		items.running = runWithVariables(ctx, program, data, data)
	}
	// The rule's series are those of out from start on. Room is made for
	// them at once where the number of items is known beforehand, and for
	// those of the rules after it over the same items (growItemsSeries).
	start := len(out.Metrics)
	if known, ok := items.expected(data, rule.Items); ok {
		out.Metrics = growItemsSeries(ctx, out.Metrics, &rule, later, known)
	}
	for index := 0; ; index++ {
		item, more := items.next()
		if !more {
			if index == 0 && rule.Histogram != nil {
				return emptyHistogram(ctx, out, &rule)
			}
			if index == 0 && requiredRule(rule, c) {
				_, failure := fail(model.MarkError(fmt.Errorf("metric %q items selected nothing", rule.Name), model.ErrMissingValue))
				return failure
			}
			break
		}
		if itemsErr, isErr := item.(error); isErr {
			// The rule's series so far are dropped with it, as they were
			// when the items were all collected before any was read.
			releaseSeries(ctx, len(out.Metrics)-start)
			out.Metrics = out.Metrics[:start]
			_, failure := fail(fmt.Errorf("metric %q items: %w", rule.Name, itemsErr))
			return failure
		}
		value, err := evaluateJQOne(ctx, item, data, rule.Expression)
		if err != nil {
			if carryOn, failure := fail(model.Errorf("metric %q item %d expression: %w", rule.Name, model.Position(index), err)); !carryOn {
				return failure
			}
			continue
		}
		if blankValue(value) {
			if requiredRule(rule, c) {
				if carryOn, failure := fail(model.MarkError(model.Errorf("metric %q value is missing for item %d", rule.Name, model.Position(index)), model.ErrMissingValue)); !carryOn {
					return failure
				}
			}
			continue
		}
		n, err := ruleValue(rule, value)
		if err != nil {
			if carryOn, failure := fail(model.Errorf("metric %q item %d: %w", rule.Name, model.Position(index), err)); !carryOn {
				return failure
			}
			continue
		}
		labels := make(map[string]string, len(rule.Labels))
		var labelErr error
		if rule.LabelsFrom != "" {
			if err := labelsFrom(ctx, labels, item, data, rule.LabelsFrom); err != nil {
				labelErr = model.Errorf("metric %q item %d labels_from %w", rule.Name, model.Position(index), err)
			}
		}
		for _, label := range rule.Labels {
			if labelErr != nil {
				break
			}
			if label.Static() {
				labels[label.Name] = label.Value
				continue
			}
			labelValue, err := evaluateJQOne(ctx, item, data, label.Expression)
			if err != nil {
				labelErr = model.Errorf("metric %q item %d label %q: %w", rule.Name, model.Position(index), label.Name, err)
				break
			}
			if labelValue != nil {
				text, err := labelText(labelValue)
				if err != nil {
					labelErr = model.Errorf("metric %q item %d label %q %w", rule.Name, model.Position(index), label.Name, err)
					break
				}
				labels[label.Name] = text
			}
		}
		if labelErr == nil {
			if missing := missingRequiredLabel(rule, labels); missing != nil {
				labelErr = model.Errorf("%w for item %d", missing, model.Position(index))
			}
		}
		if labelErr != nil {
			if carryOn, failure := fail(labelErr); !carryOn {
				return failure
			}
			continue
		}
		if rule.Histogram != nil {
			if err := observeValue(ctx, out, &rule, n, labels); err != nil {
				return err
			}
			continue
		}
		if err := takeSeries(ctx); err != nil {
			return err
		}
		out.Metrics = append(out.Metrics, model.Metric{Name: rule.Name, Help: rule.Description, Type: rule.Type, Value: n, Labels: labels})
	}
	return nil
}

// labelsFrom adds to labels one label for each key of the object that the
// rule's labels_from expression reads from item. The key is the label's
// name, and its value, written as a label expression's is (labelText), is
// the label's value. A key whose value is null or empty text adds no label,
// and neither does an expression that gives null or nothing. Anything else
// that is not an object, and a value that is an object or an array, is the
// item's failure. The rule's own labels are read after these, so a rule
// label with a key's name replaces it. Without items, the item is the whole
// document, and the labels apply to every series of the rule.
func labelsFrom(ctx context.Context, labels map[string]string, item, root any, expression string) error {
	from, err := evaluateJQOne(ctx, item, root, expression)
	if err != nil {
		return fmt.Errorf("expression: %w", err)
	}
	if from == nil {
		return nil
	}
	object, ok := from.(map[string]any)
	if !ok {
		return fmt.Errorf("gave %s, and labels are read from an object of names and values", jqKind(from))
	}
	// Of several values that are no label's the failure names the key that
	// sorts first, so it reads the same at every scrape.
	var failed error
	var at string
	for name, value := range object {
		if value == nil {
			continue
		}
		text, err := labelText(value)
		if err != nil {
			if failed == nil || name < at {
				failed, at = err, name
			}
			continue
		}
		if text != "" {
			labels[name] = text
		}
	}
	if failed != nil {
		return model.Errorf("key %s %w", model.Quoted(at), failed)
	}
	return nil
}

// jqKind names the kind of a jq value as jq's type does, with its article.
func jqKind(v any) string {
	switch v.(type) {
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	case nil:
		return "null"
	}
	return "a number"
}

// evaluateJQ runs a compiled program with input as its input and root bound
// to $root, and collects every value it produces. A field path such as .id
// is looked up without running the program when possible, giving the value
// gojq would give (expr.JQProgram.Lookup). Most expressions evaluated per
// item are field paths. The rules themselves evaluate with evaluateJQOne and
// runJQ, which keep no list of values. Their tests hold both to the results
// of this function.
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

// jqValues are the values a jq program produces, taken one at a time, so a
// caller that stops part of the way leaves the rest unmade.
type jqValues struct {
	// looked is the one value of a field path looked up without running
	// the program (expr.JQProgram.Lookup), until it is taken.
	looked    any
	hasLooked bool
	// program is the running program, until it ends.
	program interface{ Next() (any, bool) }
	// err is the error the program ended with.
	err error
}

// runJQ starts a compiled program as evaluateJQ runs one, for its values to
// be taken as they are needed.
func runJQ(ctx context.Context, input, root any, expression string) (*jqValues, error) {
	program, err := expr.CompileJQProgram(expression)
	if err != nil {
		return nil, err
	}
	if value, ok := program.Lookup(input); ok {
		return &jqValues{looked: value, hasLooked: true}, nil
	}
	return &jqValues{program: runWithVariables(ctx, program, input, root)}, nil
}

// next takes the program's next value; ok is false when there is none. An
// error ends the values, as it ends evaluateJQ, and is given again by every
// later call.
func (v *jqValues) next() (value any, ok bool, err error) {
	switch {
	case v.err != nil:
		return nil, false, v.err
	case v.hasLooked:
		v.hasLooked = false
		return v.looked, true, nil
	case v.program == nil:
		return nil, false, nil
	}
	value, ok = v.program.Next()
	if !ok {
		v.program = nil
		return nil, false, nil
	}
	if executionErr, isErr := value.(error); isErr {
		v.err, v.program = expr.JQRunError(executionErr), nil
		return nil, false, v.err
	}
	return value, true, nil
}

// rest counts the values the program has left, taking them all, for an
// error's wording. An error ends the count.
func (v *jqValues) rest() int {
	n := 0
	for {
		if _, ok, err := v.next(); !ok || err != nil {
			return n
		}
		n++
	}
}

// responseVariablesKey holds the values of the jq variables after $root for
// a response (expr.JQVariables), as a *responseVariables:
//   - $status: the response's status as a number;
//   - $headers: its headers as an object of lower-case names, each with its
//     values joined by ", ", as HTTP allows; null when the response has none;
//   - $timings, $tls, $url, $redirects, $http_version and $remote_ip: null
//     except for the request of an http or graphite collector (fetch.HTTPTrip).
type responseVariablesKey struct{}

// responseVariables are the jq variables of a response. The ones of its
// request (the trip's) are made the first time a program that reads one
// runs (expr.JQProgram.ReadsTrip), and kept after that. Most collectors'
// rules read none of them, and making $timings and $tls for every response
// cost them maps they never read.
type responseVariables struct {
	status, headers any
	trip            *fetch.HTTPTrip
	// chain is how the requests of an http collector's chain went, which
	// $steps describes; nil for none.
	chain *fetch.ChainReport
	once  sync.Once
	// read are all the variables but $params, the trip's made, once once
	// is done.
	read expr.JQBindings
	// given are the probe's parameters as the context carries them
	// (WithLabelParams), and params the object $params is, made of them
	// the first time a program that reads it runs.
	given      map[string]string
	paramsOnce sync.Once
	params     map[string]any
	// told takes what the programs' debug and stderr are given, for a
	// debug probe; nil for any other scrape (jqdebug.go).
	told *jqTold
	// scrapeTime and lastSuccess are $scrape_time and $last_success, nil
	// where the context carries no clock or no last success.
	scrapeTime, lastSuccess any
}

type scrapeClockKey struct{}

// scrapeClock is the clock of the scrape a Transform is of.
type scrapeClock struct{ now, since time.Time }

// WithScrapeClock returns a context whose Transform reads now as the time
// its scrape began, and since as the time the last successful scrape of the
// same collector, target and parameters began (zero for none). These are
// $scrape_time and $last_success in a jq or yq expression, and scrape_time
// and last_success in a Python script, each in seconds since the epoch.
func WithScrapeClock(ctx context.Context, now, since time.Time) context.Context {
	return context.WithValue(ctx, scrapeClockKey{}, scrapeClock{now: now, since: since})
}

// epochSeconds is t in seconds since the epoch, nil for no time.
func epochSeconds(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return float64(t.Unix()) + float64(t.Nanosecond())/1e9
}

// jqParams is $params: each parameter the probe gave, a param_<name> that
// is not empty, by its name, as text. A probe that gave none has the empty
// object, so $params.queue is null and never an error.
func jqParams(given map[string]string) map[string]any {
	params := make(map[string]any, len(given))
	for name, value := range given {
		if name, ok := strings.CutPrefix(name, fetch.PathParamPrefix); ok && value != "" {
			params[name] = value
		}
	}
	return params
}

// withResponseVariables puts the jq variables for r into ctx.
func withResponseVariables(ctx context.Context, r *fetch.HTTPResponse) context.Context {
	given, _ := ctx.Value(labelParamsKey{}).(map[string]string)
	told := newJQTold(ctx)
	clock, timed := ctx.Value(scrapeClockKey{}).(scrapeClock)
	if r == nil {
		if len(given) == 0 && told == nil && !timed {
			return ctx
		}
		return context.WithValue(ctx, responseVariablesKey{}, &responseVariables{given: given, told: told, scrapeTime: epochSeconds(clock.now), lastSuccess: epochSeconds(clock.since)})
	}
	vars := &responseVariables{status: r.Status(), trip: r.Trip, chain: r.Chain, given: given, told: told}
	if timed {
		vars.scrapeTime, vars.lastSuccess = epochSeconds(clock.now), epochSeconds(clock.since)
	}
	if r.Headers != nil {
		headers := make(map[string]any, len(r.Headers))
		for name, values := range r.Headers {
			headers[strings.ToLower(name)] = strings.Join(values, ", ")
		}
		vars.headers = headers
	}
	return context.WithValue(ctx, responseVariablesKey{}, vars)
}

// values are the variables to run program with, root as $root.
func (v *responseVariables) values(program *expr.JQProgram, root any) []any {
	var params any
	if program.ReadsParams {
		if v == nil {
			return expr.JQBindings{Params: map[string]any{}}.Values(root)
		}
		v.paramsOnce.Do(func() { v.params = jqParams(v.given) })
		params = v.params
	}
	if v == nil {
		return expr.JQBindings{}.Values(root)
	}
	if !program.ReadsTrip {
		return expr.JQBindings{Status: v.status, Headers: v.headers, Params: params, ScrapeTime: v.scrapeTime, LastSuccess: v.lastSuccess}.Values(root)
	}
	v.once.Do(func() {
		trip := v.trip
		v.read = expr.JQBindings{Status: v.status, Headers: v.headers, Timings: trip.JQTimings(), TLS: trip.JQTLS(), URL: trip.JQURL(), Redirects: trip.JQRedirects(), HTTPVersion: trip.JQHTTPVersion(), RemoteIP: trip.JQRemoteIP(), Steps: v.chain.JQSteps()}
	})
	read := v.read
	read.Params, read.ScrapeTime, read.LastSuccess = params, v.scrapeTime, v.lastSuccess
	return read.Values(root)
}

// runWithVariables runs program on input with the jq variables of ctx's
// response, root as $root.
func runWithVariables(ctx context.Context, program *expr.JQProgram, input, root any) gojq.Iter {
	vars, _ := ctx.Value(responseVariablesKey{}).(*responseVariables)
	code := program.Code
	if program.Tells && vars != nil && vars.told != nil {
		code = vars.told.program(program)
	}
	return code.RunWithContext(ctx, input, vars.values(program, root)...)
}

// evaluateJQOne runs a program that must produce at most one value; no value
// is reported as nil. It is evaluateJQ without the list of values. An
// expression evaluated once per item and label is nearly always a field
// path, whose single value needs no list. For any other expression, only the
// first value and the number of values are kept.
func evaluateJQOne(ctx context.Context, input, root any, expression string) (any, error) {
	program, err := expr.CompileJQProgram(expression)
	if err != nil {
		return nil, err
	}
	if value, ok := program.Lookup(input); ok {
		return value, nil
	}
	iterator := runWithVariables(ctx, program, input, root)
	var first any
	count := 0
	for {
		value, ok := iterator.Next()
		if !ok {
			break
		}
		if executionErr, ok := value.(error); ok {
			return nil, expr.JQRunError(executionErr)
		}
		if count == 0 {
			first = value
		}
		count++
	}
	if count > 1 {
		return nil, model.Errorf("expression %q produced %d values for one item; it must produce at most one", expression, model.Size(count))
	}
	return first, nil
}
