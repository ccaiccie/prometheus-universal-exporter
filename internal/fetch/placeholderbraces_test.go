package fetch

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// A brace before a placeholder is a brace (requesttemplate.go,
// parsePlaceholdersOf): where `{{` opens a placeholder only when param_
// follows it, a `{{` that opens none is passed by one byte, so that the
// second of its braces can be the first of two that do.

// placeholderPlace is how one kind of place has its text read for
// placeholders: the arguments the parser is given for it.
type placeholderPlace struct {
	name            string
	where           string
	strict, filters bool
	unfiltered      string
}

// placeholderPlaces are the places a placeholder is filled in, each as its
// reader calls the parser: a header value, a query value, a gRPC metadata
// value and a Graphite expression (TemplateField.parse without filters), a
// body and a gRPC message (with them), a label value (ParseLabelParams),
// and the path, the one place where every `{{` must open a placeholder.
var placeholderPlaces = []placeholderPlace{
	{name: "a header, query or metadata value or a Graphite expression", where: "request.headers.X", unfiltered: "filters apply only in request.body, and a path, header or query value is always encoded one way"},
	{name: "a body or a gRPC message", where: "request.body", filters: true, unfiltered: "filters apply only in request.body, and a path, header or query value is always encoded one way"},
	{name: "a label value", where: "transform.labels.l", unfiltered: labelUnfiltered},
	{name: "the path", where: "request.path", strict: true, unfiltered: "filters apply only in request.body, and a path, header or query value is always encoded one way"},
}

// A brace before a placeholder is text, and the placeholder after it is
// read, in every place but the path: what is wrong with the placeholder is
// refused as it is anywhere else. The path refuses the third brace.
func TestABraceBeforeAPlaceholderIsABrace(t *testing.T) {
	type read struct {
		// placeholders are the texts of the placeholders found.
		placeholders []string
		// refused is a part of the refusal, "" for none.
		refused string
	}
	for _, tc := range []struct {
		text      string
		now       read
		nowInBody *read // where a body's reading differs from the others'
	}{
		{text: "{{{param_a}}}", now: read{placeholders: []string{"{{param_a}}"}}},
		{text: `{"a":{{{param_a}}}`, now: read{placeholders: []string{"{{param_a}}"}}},
		{text: "{{{param_a}}}-{{param_b:x}}", now: read{placeholders: []string{"{{param_a}}", "{{param_b:x}}"}}},
		{text: "{{{{{param_a:d}}}}}", now: read{placeholders: []string{"{{param_a:d}}"}}},
		{text: "{{{param_a}},db}", now: read{placeholders: []string{"{{param_a}}"}}},
		{text: "{{{ param_a}}", now: read{refused: "has a placeholder with a space after {{"}},
		{text: "{{{\tparam_a}}", now: read{refused: "has a placeholder with a space after {{"}},
		{text: "{{{param_a", now: read{refused: `has an unclosed placeholder at "{{param_a"`}},
		{text: "{{{param_a-b}}}", now: read{refused: "placeholder {{param_a-b}} is not a path parameter"}},
		{text: `{"a":{{{param_a|json}}}`, now: read{refused: "placeholder {{param_a|json}} has a filter"}, nowInBody: &read{placeholders: []string{"{{param_a|json}}"}}},
	} {
		for _, place := range placeholderPlaces {
			now, nowErr := parsePlaceholdersOf(place.where, tc.text, place.strict, place.filters, place.unfiltered)
			if place.strict {
				if nowErr == nil {
					t.Errorf("%s, %q: taken, want the third brace refused", place.name, tc.text)
				}
				continue
			}
			want := tc.now
			if place.filters && tc.nowInBody != nil {
				want = *tc.nowInBody
			}
			var found []string
			for _, p := range now {
				found = append(found, tc.text[p.Start:p.End])
			}
			if !slices.Equal(found, want.placeholders) || (nowErr == nil) != (want.refused == "") || nowErr != nil && !strings.Contains(nowErr.Error(), want.refused) {
				t.Errorf("%s, %q: read as %q, %v\nwant %q, %q", place.name, tc.text, found, nowErr, want.placeholders, want.refused)
			}
		}
	}
}

// Each place writes the value between the braces around it: a header and a
// query value as given, a body under its filter, a label value as given.
// Braces that open nothing stay text, two before two that open a
// placeholder and one before them alike, and `{{ param_x }}` with blanks
// is refused in each place as it was.
func TestAValueIsFilledInBetweenTheBracesAroundIt(t *testing.T) {
	params := map[string]string{"param_x": `a"b`, "param_a": "acme"}
	for _, tc := range []struct {
		field TemplateField
		want  string
	}{
		{TemplateField{"request.headers.X-Set", "{{{param_x}}}", "header"}, `{a"b}`},
		{TemplateField{"request.query.set", "{{{param_x}}}", "query"}, `{a"b}`},
		{TemplateField{"request.metadata.x-set", "{{{param_x}}}", "header"}, `{a"b}`},
		{TemplateField{"request.body", `{"a":{{{param_x}}}`, "body"}, `{"a":{a"b}`},
		{TemplateField{"request.body", `{"a":{{{param_x|json}}}`, "body"}, `{"a":{"a\"b"}`},
		{TemplateField{"request.body", `{"filter":{{{param_x|raw}}}`, "body"}, `{"filter":{a"b}`},
		{TemplateField{"request.message", `{"a":{{{param_x|json}}}`, "body"}, `{"a":{"a\"b"}`},
		{TemplateField{"request.targets[0]", "app.{{{param_a}},db}.cpu", "graphite"}, "app.{acme,db}.cpu"},
		{TemplateField{"request.headers.X-Set", "{{ {{param_a}}", "header"}, "{{ acme"},
		{TemplateField{"request.headers.X-Set", "{{{{param_a}}}}", "header"}, "{{acme}}"},
		{TemplateField{"request.body", "{{{{{param_a}}}}}", "body"}, "{{{acme}}}"},
		{TemplateField{"request.body", `{{"not": "one"}} {{{x}}} {{{ }}}`, "body"}, `{{"not": "one"}} {{{x}}} {{{ }}}`},
	} {
		if got, err := tc.field.Render(params); err != nil || got != tc.want {
			t.Errorf("%s %q: %q, %v\nwant %q", tc.field.Where, tc.field.Text, got, err, tc.want)
		}
	}
	for _, field := range []TemplateField{
		{"request.headers.X-Set", "{{ param_x }}", "header"},
		{"request.query.set", "{{ param_x }}", "query"},
		{"request.body", "{{ param_x }}", "body"},
		{"request.body", "{{{ param_x }}}", "body"},
	} {
		if _, err := field.Render(params); err == nil || err.Error() != field.Where+" has a placeholder with a space after {{; write {{param_<name>}} without spaces" {
			t.Errorf("%s %q: %v", field.Where, field.Text, err)
		}
	}

	// A label value, of transform.labels and of a rule, alone in the value
	// and beside another placeholder.
	c := labelled(t, labelCollector(
		map[string]string{"set": "{{{param_a}}}-{{param_b:x}}", "one": "{{{param_a}}}", "two": "{{ {{param_a}}", "four": "{{{{param_a}}}}", "none": "{{{x}}} {{ }}"},
		model.LabelRule{Name: "source", Value: "{{{param_a}}}"},
	))
	if fields := TemplatedFields(c); !slices.Equal(fields, []string{"transform.labels.four", "transform.labels.one", "transform.labels.set", "transform.labels.two"}) || !TemplatedRuleLabel(c, 0, 0) {
		t.Errorf("the label values that are filled: %v", fields)
	}
	filled, err := FilledLabels(c, params)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"set": "{acme}-x", "one": "{acme}", "two": "{{ acme", "four": "{{acme}}", "none": "{{{x}}} {{ }}"}; !reflect.DeepEqual(filled.Transform.Labels, want) {
		t.Errorf("transform.labels are filled as %q, want %q", filled.Transform.Labels, want)
	}
	if got := filled.Metrics[0].Labels[0].Value; got != "{acme}" {
		t.Errorf("a rule's label is filled as %q", got)
	}
	// The parameter after the brace is one the collector takes: a probe may
	// give it, and must, as it has no default.
	if unused, err := CheckRequestParams(c, RequestOverrides{Params: map[string]string{"param_a": "acme"}}); err != nil || len(unused) != 0 {
		t.Errorf("a probe that gives the parameter after the brace: unused %v, %v", unused, err)
	}
	if _, err := CheckRequestParams(c, RequestOverrides{}); err == nil || !strings.Contains(err.Error(), "needs param_a, which the probe did not supply and which has no default") {
		t.Errorf("a probe that leaves it out: %v", err)
	}
	for _, value := range []string{"{{ param_x }}", "{{{ param_x }}}"} {
		spaced := labelCollector(map[string]string{"set": value})
		if err := readLabels(&spaced); err == nil || !strings.Contains(err.Error(), "transform.labels.set has a placeholder with a space after {{") {
			t.Errorf("a label value %q: %v", value, err)
		}
	}
}
