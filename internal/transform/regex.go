package transform

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/eenchev/prometheus-universal-exporter/internal/expr"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The regex transform: a pattern's capture groups as a rule's value and
// labels.

func transformRegex(ctx context.Context, text string, rules []model.MetricRule, c *model.Collector) (*model.MetricSet, error) {
	out := &model.MetricSet{}
	for _, rule := range rules {
		re, err := expr.CompileRegex(rule.Expression)
		if err != nil {
			if handleMetricError(ctx, c, rule, err) {
				continue
			}
			return nil, ruleFailure(c, rule, fmt.Errorf("metric %q regex: %w", rule.Name, err))
		}
		matches, found := regexMatches(ctx, re, text)
		match, ok := matches()
		if !ok && rule.Histogram != nil {
			if err := emptyHistogram(ctx, out, &rule); err != nil {
				return nil, err
			}
			continue
		}
		if !ok {
			if requiredRule(rule, c) {
				missing := model.MarkError(fmt.Errorf("regex for metric %q matched no text", rule.Name), model.ErrMissingValue)
				if handleMetricError(ctx, c, rule, missing) {
					continue
				}
				return nil, ruleFailure(c, rule, missing)
			}
			continue
		}
		// Which capture group is the value and which each label reads is the
		// same for every match, so it is looked up once for the rule and not
		// once a match.
		value := regexValueGroup(re)
		captures := labelCaptures(rule.Labels, re.SubexpNames())
		out.Metrics = growRuleSeries(ctx, out.Metrics, &rule, found)
		for ; ok; match, ok = matches() {
			if err := interrupted(ctx, rule); err != nil {
				return nil, err
			}
			if err := regexSeries(ctx, out, text, match, value, captures, rule, c); err != nil {
				return nil, err
			}
		}
	}
	return noSeriesIsNil(out), nil
}

// regexMatches returns the matches of re in text one at a time, as
// FindAllStringSubmatchIndex finds them, without finding them all at once
// when the series budget is smaller. It asks for one more match than the
// budget has room for, which is where the scrape fails if every match is a
// series. Only when some were not (a blank capture, a value its rule carried
// on without) does it ask for more, twice as many each time. regexp cannot
// resume a search where one stopped, since ^ and \b depend on the text
// before it, so each call searches from the start. Doubling keeps that to
// twice the work of one search. It also returns how many matches the first
// search found, which is all of them unless the budget cut it short.
func regexMatches(ctx context.Context, re *regexp.Regexp, text string) (func() ([]int, bool), int) {
	room := seriesRoom(ctx)
	want := -1
	if room >= 0 {
		want = room + 1
	}
	matches := re.FindAllStringSubmatchIndex(text, want)
	next := 0
	return func() ([]int, bool) {
		if next == len(matches) && want >= 0 && len(matches) == want {
			want = max(2*len(matches), len(matches)+seriesRoom(ctx)+1)
			more := re.FindAllStringSubmatchIndex(text, want)
			matches = more
		}
		if next == len(matches) {
			return nil, false
		}
		next++
		return matches[next-1], true
	}, len(matches)
}

// regexValueName names the capture group that holds a regex rule's value:
// (?P<value>\d+). Use it when the value comes after the text a label reads,
// such as a station at the start of a report's line and the temperature
// near its end. There the first group would be the label's.
const regexValueName = "value"

// regexValueGroup is the number of the capture group that is the value of a
// regex rule: the one named value, and without one the first, which the
// configuration requires a regex to have.
func regexValueGroup(re *regexp.Regexp) int {
	if index := re.SubexpIndex(regexValueName); index > 0 {
		return index
	}
	return 1
}

// labelCaptures is, for each label of a regex rule, the capture group it
// reads, by number or by name, as captureIndex finds it: -1 for a group the
// expression has not, and for a static label, which reads none.
func labelCaptures(labels []model.LabelRule, names []string) []int {
	captures := make([]int, len(labels))
	for i, label := range labels {
		captures[i] = -1
		if !label.Static() {
			captures[i] = captureIndex(label.Expression, names)
		}
	}
	return captures
}

// regexSeries adds the series of one match to out; value is the rule's
// regexValueGroup and captures its labelCaptures. An error is the scrape's
// failure; a match the rule's error mode carries on without adds nothing.
func regexSeries(ctx context.Context, out *model.MetricSet, text string, match []int, value int, captures []int, rule model.MetricRule, c *model.Collector) error {
	// The capture group named value is the value; without one, the first
	// group is. The configuration refuses a regex without a group. A group
	// that took no part in the match (as an optional one can) or that
	// captured only blanks is a missing value, like a match that never happened.
	start, end := match[2*value], match[2*value+1]
	if start < 0 || isBlank(text[start:end]) {
		if requiredRule(rule, c) {
			group := "first capture group"
			if value != 1 {
				group = "capture group named " + regexValueName
			}
			missing := model.MarkError(fmt.Errorf("regex for metric %q matched, but its %s captured no value", rule.Name, group), model.ErrMissingValue)
			if handleMetricError(ctx, c, rule, missing) {
				return nil
			}
			return ruleFailure(c, rule, missing)
		}
		return nil
	}
	n, err := ruleTextValue(rule, text[start:end])
	if err != nil {
		if handleMetricError(ctx, c, rule, err) {
			return nil
		}
		return ruleFailure(c, rule, fmt.Errorf("metric %q: %w", rule.Name, err))
	}
	labels := make(map[string]string, len(rule.Labels))
	for i, label := range rule.Labels {
		if label.Static() {
			labels[label.Name] = label.Value
			continue
		}
		index := captures[i]
		if index >= 0 && 2*index+1 < len(match) && match[2*index] >= 0 {
			labels[label.Name] = text[match[2*index]:match[2*index+1]]
		}
	}
	if missing := missingRequiredLabel(rule, labels); missing != nil {
		if handleMetricError(ctx, c, rule, missing) {
			return nil
		}
		return ruleFailure(c, rule, missing)
	}
	if rule.Histogram != nil {
		return observeValue(ctx, out, &rule, n, labels)
	}
	if err := takeSeries(ctx); err != nil {
		return err
	}
	out.Metrics = append(out.Metrics, model.Metric{Name: rule.Name, Help: rule.Description, Type: rule.Type, Value: n, Labels: labels})
	return nil
}

func captureIndex(value string, names []string) int {
	if index, err := strconv.Atoi(value); err == nil {
		return index
	}
	for index, name := range names {
		if name == value {
			return index
		}
	}
	return -1
}
