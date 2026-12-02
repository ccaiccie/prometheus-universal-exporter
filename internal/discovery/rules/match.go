package rules

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"gopkg.in/yaml.v3"
)

// A match is a mapping of field paths to what the field must be: a value,
// ~ and an RE2 regular expression the whole value must match, or a list of
// these, any of which will do. A mapping in place of a value matches the
// keys of a map field, or the fields below a path: pod.labels: {app: web} is
// pod.labels.app: web. type, key and observer are the endpoint's own. An
// endpoint without the field never matches it, whatever the value.

// condition is one path of a match and the values it takes.
type condition struct {
	path   string
	values []valueTest
}

// valueTest is one value a field may be: text, or a regular expression.
type valueTest struct {
	text string
	re   *regexp.Regexp
}

func (v valueTest) takes(s string) bool {
	if v.re != nil {
		return v.re.MatchString(s)
	}
	return v.text == s
}

// matcher is a match, its conditions in path order.
type matcher struct {
	conditions []condition
}

// readMatch reads a match's mapping.
func readMatch(node *yaml.Node) (*matcher, error) {
	if node.Kind != yaml.MappingNode || len(node.Content) == 0 {
		return nil, errors.New("match must be a mapping of field paths to values, such as {type: port, port_name: metrics}")
	}
	m := &matcher{}
	if err := m.read("", node); err != nil {
		return nil, err
	}
	slices.SortFunc(m.conditions, func(a, b condition) int { return strings.Compare(a.path, b.path) })
	return m, nil
}

func (m *matcher) read(prefix string, node *yaml.Node) error {
	for i := 0; i+1 < len(node.Content); i += 2 {
		path := prefix + node.Content[i].Value
		value := node.Content[i+1]
		switch value.Kind {
		case yaml.MappingNode:
			if len(value.Content) == 0 {
				return fmt.Errorf("match %s is an empty mapping", path)
			}
			if err := m.read(path+".", value); err != nil {
				return err
			}
			continue
		case yaml.ScalarNode:
			t, err := readValue(path, value)
			if err != nil {
				return err
			}
			m.conditions = append(m.conditions, condition{path: path, values: []valueTest{t}})
		case yaml.SequenceNode:
			if len(value.Content) == 0 {
				return fmt.Errorf("match %s is an empty list, which nothing matches", path)
			}
			c := condition{path: path}
			for _, item := range value.Content {
				if item.Kind != yaml.ScalarNode {
					return fmt.Errorf("match %s lists something other than a value", path)
				}
				t, err := readValue(path, item)
				if err != nil {
					return err
				}
				c.values = append(c.values, t)
			}
			m.conditions = append(m.conditions, c)
		default:
			return fmt.Errorf("match %s is not a value, a list of values or a mapping", path)
		}
	}
	return nil
}

func readValue(path string, node *yaml.Node) (valueTest, error) {
	if node.Tag == "!!null" {
		return valueTest{}, fmt.Errorf("match %s is null; an endpoint without the field never matches, so write the value it must have", path)
	}
	if expr, ok := strings.CutPrefix(node.Value, "~"); ok {
		re, err := regexp.Compile("^(?:" + expr + ")$")
		if err != nil {
			return valueTest{}, fmt.Errorf("match %s: %q is not an RE2 regular expression: %w", path, expr, err)
		}
		return valueTest{re: re}, nil
	}
	return valueTest{text: node.Value}, nil
}

// types are the endpoint types the match allows by a type condition of
// values alone, or nil when it allows any.
func (m *matcher) types() []string {
	for _, c := range m.conditions {
		if c.path != "type" {
			continue
		}
		var out []string
		for _, v := range c.values {
			if v.re != nil {
				return nil
			}
			out = append(out, v.text)
		}
		return out
	}
	return nil
}

// matches says the endpoint has every field the match names, each of a
// value it takes; when it does not, why names the first that fails.
func (m *matcher) matches(e *discovery.Endpoint) (ok bool, why string) {
	for _, c := range m.conditions {
		v, has := own(e, c.path)
		if !has {
			v, has = lookup(e, c.path)
		}
		if !has {
			return false, "it has no " + c.path
		}
		if !slices.ContainsFunc(c.values, func(t valueTest) bool { return t.takes(v) }) {
			return false, fmt.Sprintf("its %s is %q", c.path, shownValue(e, c.path, v))
		}
	}
	return true, ""
}

// own is the endpoint's type, key or observer, which are no fields.
func own(e *discovery.Endpoint, path string) (string, bool) {
	switch path {
	case "type":
		return e.Type, true
	case "key":
		return e.Key, true
	case "observer":
		return e.Observer, true
	}
	return "", false
}
