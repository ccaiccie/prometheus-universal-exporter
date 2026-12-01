package rules

import (
	"errors"
	"fmt"
	"strings"
)

// A template is text with endpoint placeholders: {{endpoint.<path>}}, the
// endpoint's field at path, and {{endpoint.<path>:-<default>}}, which is
// default when the endpoint has no such field. Any other {{...}}, such as a
// collector's {{param_<name>}}, is text the template keeps. A template is
// filled in one pass, left to right: a field's value is never read again for
// placeholders, so a value holding {{ is kept as it is.

const placeholderOpen = "{{endpoint."

// template is a parsed template: text, then a placeholder, and so on.
type template struct {
	text  []string
	holes []hole
}

// hole is a placeholder: the path it reads, and its default when it has one.
type hole struct {
	path, fallback string
	hasFallback    bool
}

// parseTemplate parses s. A placeholder with a filter, such as
// {{endpoint.host | lower}}, or one that is not closed, is refused.
func parseTemplate(s string) (*template, error) {
	t := &template{}
	rest := s
	for {
		i := strings.Index(rest, placeholderOpen)
		if i < 0 {
			t.text = append(t.text, rest)
			return t, nil
		}
		t.text = append(t.text, rest[:i])
		inner, after, ok := strings.Cut(rest[i+len(placeholderOpen):], "}}")
		if !ok {
			return nil, fmt.Errorf("%q has a placeholder %s that is not closed with }}", s, placeholderOpen)
		}
		var h hole
		h.path, h.fallback, h.hasFallback = strings.Cut(inner, ":-")
		switch {
		case h.path == "":
			return nil, fmt.Errorf("%q has a placeholder {{endpoint.}} that names no field", s)
		case strings.ContainsAny(h.path, "| \t{"):
			return nil, fmt.Errorf("%q has the placeholder {{endpoint.%s}}, but a placeholder is a field's path alone, with :- and a default if one is wanted; filters are not taken", s, inner)
		case strings.Contains(h.fallback, "{{"):
			return nil, fmt.Errorf("%q has a placeholder whose default holds {{; a default is text", s)
		}
		t.holes = append(t.holes, h)
		rest = after
	}
}

// paths are the fields the template reads, and those it needs: read with
// no default.
func (t *template) paths() (all, needed []string) {
	for _, h := range t.holes {
		all = append(all, h.path)
		if !h.hasFallback {
			needed = append(needed, h.path)
		}
	}
	return all, needed
}

// errUnfilled says a template needs a field the endpoint lacks.
var errUnfilled = errors.New("unfilled")

// unfilledError names the field a template needed and the endpoint lacked.
type unfilledError struct{ path string }

func (e *unfilledError) Error() string {
	return "the endpoint has no " + e.path + ", which a placeholder without a default reads"
}

func (e *unfilledError) Is(target error) bool { return target == errUnfilled }

// fill is the template with each placeholder replaced by get's value of its
// path, or its default. A path get has no value for and that has no default
// is an unfilledError.
func (t *template) fill(get func(path string) (string, bool)) (string, error) {
	if len(t.holes) == 0 {
		return t.text[0], nil
	}
	var b strings.Builder
	for i, h := range t.holes {
		b.WriteString(t.text[i])
		v, ok := get(h.path)
		switch {
		case ok:
			b.WriteString(v)
		case h.hasFallback:
			b.WriteString(h.fallback)
		default:
			return "", &unfilledError{path: h.path}
		}
	}
	b.WriteString(t.text[len(t.holes)])
	return b.String(), nil
}

// hasPlaceholder says s holds an endpoint placeholder.
func hasPlaceholder(s string) bool { return strings.Contains(s, placeholderOpen) }
