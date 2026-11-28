package transform

import (
	"context"
	"fmt"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/eenchev/prometheus-universal-exporter/internal/expr"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"golang.org/x/net/html"
)

// The css transform: goquery selections of an HTML document, per metric or
// per item.

func transformCSS(ctx context.Context, doc *goquery.Document, rules []model.MetricRule, c *model.Collector) (*model.MetricSet, error) {
	out := &model.MetricSet{}
	// A rule without items makes one series, and one with items adds its
	// own room when it knows how many it selected.
	single := 0
	for i := range rules {
		if rules[i].Items == "" {
			single++
		}
	}
	out.Metrics = growSeries(ctx, out.Metrics, single)
	for _, rule := range rules {
		if rule.Items != "" {
			if err := transformCSSItems(ctx, out, doc, rule, c); err != nil {
				return nil, err
			}
			continue
		}
		matcher, err := expr.CompileCSS(rule.Expression)
		if err != nil {
			err = fmt.Errorf("metric %q CSS selector %q: %w", rule.Name, rule.Expression, err)
			if handleMetricError(ctx, c, rule, err) {
				continue
			}
			return nil, ruleFailure(c, rule, err)
		}
		selection := doc.FindMatcher(matcher)
		if rule.Histogram != nil {
			if err := cssHistogram(ctx, out, selection.Nodes, rule, c); err != nil {
				return nil, err
			}
			continue
		}
		if selection.Length() == 0 {
			if requiredRule(rule, c) {
				missing := model.MarkError(fmt.Errorf("metric %q CSS selector %q matched no nodes", rule.Name, rule.Expression), model.ErrMissingValue)
				if handleMetricError(ctx, c, rule, missing) {
					continue
				}
				return nil, ruleFailure(c, rule, missing)
			}
			continue
		}
		// Without items a rule is one series, whose labels are static:
		// validation refuses expression labels, which need items. Several
		// elements would be several series no label tells apart.
		if selection.Length() > 1 {
			err := model.Errorf("metric %q CSS selector %q matched %d elements, but without items a css metric is one value; set items to the elements, such as '#servers tr:has(td)', and select the value and each label within one", rule.Name, rule.Expression, model.Size(selection.Length()))
			if handleMetricError(ctx, c, rule, err) {
				continue
			}
			return nil, ruleFailure(c, rule, err)
		}
		text := strings.TrimSpace(htmlText(selection.Nodes[0]))
		if isBlank(text) {
			if requiredRule(rule, c) {
				missing := model.MarkError(fmt.Errorf("metric %q value is missing: CSS selector %q matched an element without a value", rule.Name, rule.Expression), model.ErrMissingValue)
				if handleMetricError(ctx, c, rule, missing) {
					continue
				}
				return nil, ruleFailure(c, rule, missing)
			}
			continue
		}
		value, err := ruleTextValue(rule, text)
		if err != nil {
			err = fmt.Errorf("metric %q: %w", rule.Name, err)
			if handleMetricError(ctx, c, rule, err) {
				continue
			}
			return nil, ruleFailure(c, rule, err)
		}
		labels := make(map[string]string, len(rule.Labels))
		for _, label := range rule.Labels {
			if label.Static() {
				labels[label.Name] = label.Value
			}
		}
		if err := takeSeries(ctx); err != nil {
			return nil, err
		}
		out.Metrics = append(out.Metrics, model.Metric{Name: rule.Name, Help: rule.Description, Type: rule.Type, Value: value, Labels: labels})
	}
	return noSeriesIsNil(out), nil
}

// cssHistogram counts in its histogram the values of a histogram rule
// without items: the whole text of each element its selector matched. A
// rule of another type refuses more than one such element, since nothing
// would tell their series apart. A histogram's values need nothing to tell
// them apart, and its labels are static, as for every css rule without
// items. An element without a value is a missing value, and one that is not
// a number is a failing value. Each is handled by required and error_mode,
// and under log and ignore the rule carries on with the other elements.
func cssHistogram(ctx context.Context, out *model.MetricSet, elements []*html.Node, rule model.MetricRule, c *model.Collector) error {
	if len(elements) == 0 {
		return emptyHistogram(ctx, out, &rule)
	}
	labels := make(map[string]string, len(rule.Labels))
	for _, label := range rule.Labels {
		labels[label.Name] = label.Value
	}
	for i, element := range elements {
		if err := interrupted(ctx, rule); err != nil {
			return err
		}
		text := strings.TrimSpace(htmlText(element))
		var problem error
		var value float64
		if isBlank(text) {
			if !requiredRule(rule, c) {
				continue
			}
			problem = model.MarkError(model.Errorf("metric %q value is missing for element %d: CSS selector %q matched an element without a value", rule.Name, model.Position(i), rule.Expression), model.ErrMissingValue)
		} else if v, err := ruleTextValue(rule, text); err != nil {
			problem = model.Errorf("metric %q element %d: %w", rule.Name, model.Position(i), err)
		} else {
			value = v
		}
		if problem != nil {
			if handleMetricError(ctx, c, rule, problem) {
				continue
			}
			return ruleFailure(c, rule, problem)
		}
		if err := observeValue(ctx, out, &rule, value, labels); err != nil {
			return err
		}
	}
	return nil
}

// transformCSSItems evaluates a rule item by item, as transformJQItems does:
// items selects the elements the metric is about — table rows, status
// entries — and the value selector and every label selector are matched
// within one item at a time. Without items the value is the whole text of
// each selected element, so a label can only read text that is part of the
// number; with items, the value and the labels are cells of the same row.
//
// Within one item the value selector and each label selector must match at
// most one element; more is an error, since there would be no telling which
// belongs to the series. A value selector matching nothing is a missing
// metric for that item, handled by required and error_mode like any other; a
// label selector matching nothing leaves the label off.
func transformCSSItems(ctx context.Context, out *model.MetricSet, doc *goquery.Document, rule model.MetricRule, c *model.Collector) error {
	fail := func(err error) (bool, error) {
		if handleMetricError(ctx, c, rule, err) {
			return true, nil
		}
		return false, ruleFailure(c, rule, err)
	}
	itemsMatcher, err := expr.CompileCSS(rule.Items)
	if err != nil {
		_, failure := fail(fmt.Errorf("metric %q items CSS selector %q: %w", rule.Name, rule.Items, err))
		return failure
	}
	valueMatcher, err := expr.CompileCSS(rule.Expression)
	if err != nil {
		_, failure := fail(fmt.Errorf("metric %q CSS selector %q: %w", rule.Name, rule.Expression, err))
		return failure
	}
	items := doc.FindMatcher(itemsMatcher)
	if items.Length() == 0 && rule.Histogram != nil {
		return emptyHistogram(ctx, out, &rule)
	}
	if items.Length() == 0 && requiredRule(rule, c) {
		_, failure := fail(model.MarkError(fmt.Errorf("metric %q items CSS selector %q matched no nodes", rule.Name, rule.Items), model.ErrMissingValue))
		return failure
	}
	// The rule adds its series to the set itself, with room made for one of
	// each item.
	out.Metrics = growRuleSeries(ctx, out.Metrics, &rule, items.Length())
	// What a selector matches within every item is found once, for all the
	// items together, when the first item needs it (cssWithinItems).
	var valueWithin *cssWithin
	labelsWithin := make([]*cssWithin, len(rule.Labels))
	labelErrs := make([]error, len(rule.Labels))
	// one is the trimmed text of the element selector matches within item, or
	// false when it matches none.
	one := func(within *cssWithin, index int, selector string) (string, bool, error) {
		switch within.count[index] {
		case 0:
			return "", false, nil
		case 1:
			return strings.TrimSpace(htmlText(within.first[index])), true, nil
		default:
			return "", false, model.Errorf("metric %q item %d: CSS selector %q matched %d elements; within an item it must match at most one", rule.Name, model.Position(index), selector, model.Size(within.count[index]))
		}
	}
	for index := range items.Length() {
		if err := interrupted(ctx, rule); err != nil {
			return err
		}
		if valueWithin == nil {
			valueWithin = cssWithinItems(items.Nodes, valueMatcher)
		}
		text, found, err := one(valueWithin, index, rule.Expression)
		if err == nil && (!found || isBlank(text)) {
			if !requiredRule(rule, c) {
				continue
			}
			why := "matched nothing"
			if found {
				why = "matched an element without a value"
			}
			err = model.MarkError(model.Errorf("metric %q value is missing for item %d: CSS selector %q %s", rule.Name, model.Position(index), rule.Expression, why), model.ErrMissingValue)
		}
		var value float64
		if err == nil {
			value, err = ruleTextValue(rule, text)
			if err != nil {
				err = model.Errorf("metric %q item %d: %w", rule.Name, model.Position(index), err)
			}
		}
		labels := make(map[string]string, len(rule.Labels))
		for l, label := range rule.Labels {
			if err != nil {
				break
			}
			if label.Static() {
				labels[label.Name] = label.Value
				continue
			}
			if labelsWithin[l] == nil && labelErrs[l] == nil {
				matcher, compileErr := expr.CompileCSS(label.Expression)
				if compileErr != nil {
					labelErrs[l] = fmt.Errorf("metric %q label %q CSS selector %q: %w", rule.Name, label.Name, label.Expression, compileErr)
				} else {
					labelsWithin[l] = cssWithinItems(items.Nodes, matcher)
				}
			}
			if labelErrs[l] != nil {
				err = labelErrs[l]
				break
			}
			var labelText string
			if labelText, _, err = one(labelsWithin[l], index, label.Expression); err == nil {
				labels[label.Name] = labelText
			}
		}
		if err == nil {
			if missing := missingRequiredLabel(rule, labels); missing != nil {
				err = model.Errorf("%w for item %d", missing, model.Position(index))
			}
		}
		if err != nil {
			if carryOn, failure := fail(err); !carryOn {
				return failure
			}
			continue
		}
		if rule.Histogram != nil {
			if err := observeValue(ctx, out, &rule, value, labels); err != nil {
				return err
			}
			continue
		}
		if err := takeSeries(ctx); err != nil {
			return err
		}
		out.Metrics = append(out.Metrics, model.Metric{Name: rule.Name, Help: rule.Description, Type: rule.Type, Value: value, Labels: labels})
	}
	return nil
}

// cssWithin is what one selector matches within each item of a css rule
// with items: count[i] is how many nodes it matches among the descendants of
// items[i], and first[i] the first of them in document order, as
// goquery's FindMatcher on that item alone finds them.
type cssWithin struct {
	count []int
	first []*html.Node
}

// cssWithinItems finds what selector matches within every item, in one walk
// of the items' subtrees. Matching item by item walked each item's subtree
// separately. Items nested in one another (divs or list entries hundreds
// deep) were walked once for every item around them, and each walk's matches
// were copied out, which cost the depth times the body. Whether a node
// matches a selector depends on the node and the document around it, never
// on the item it is looked for in. So each node is matched once here, and
// what lies within an item is the run of matches found while its subtree is
// walked. items are in document order, as a selection from the document
// holds them, so the walk meets nested items in that order. As in goquery,
// an item's candidates are its element children and everything beneath
// them. A text node directly under an item is not one of that item's, but
// is one of every item around it.
func cssWithinItems(items []*html.Node, selector goquery.Matcher) *cssWithin {
	w := &cssWithinWalk{
		items:    items,
		selector: selector,
		matched:  make([]*html.Node, 0, len(items)),
		within:   &cssWithin{count: make([]int, len(items)), first: make([]*html.Node, len(items))},
	}
	for w.next < len(items) {
		w.next++
		w.item(w.next - 1)
	}
	return w.within
}

// cssWithinWalk is the state of cssWithinItems' walk: matched holds every
// match found so far, in document order, and next is the item the walk
// meets next.
type cssWithinWalk struct {
	items    []*html.Node
	selector goquery.Matcher
	matched  []*html.Node
	next     int
	within   *cssWithin
}

// item walks what is beneath items[i] and counts what was matched among its
// element children's subtrees as its own.
func (w *cssWithinWalk) item(i int) {
	first := -1
	for child := w.items[i].FirstChild; child != nil; child = child.NextSibling {
		before := len(w.matched)
		w.node(child)
		if child.Type != html.ElementNode || len(w.matched) == before {
			continue
		}
		w.within.count[i] += len(w.matched) - before
		if first < 0 {
			first = before
		}
	}
	if first >= 0 {
		w.within.first[i] = w.matched[first]
	}
}

// node matches a node beneath an item, and walks what is beneath it: as an
// item of its own when it is the item the walk meets next.
func (w *cssWithinWalk) node(n *html.Node) {
	if w.selector.Match(n) {
		w.matched = append(w.matched, n)
	}
	if w.next < len(w.items) && w.items[w.next] == n {
		w.next++
		w.item(w.next - 1)
		return
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		w.node(child)
	}
}
