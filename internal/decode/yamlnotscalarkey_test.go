package decode

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"gopkg.in/yaml.v3"
)

// yamlNotScalarKeyWords is the problem of a document with a mapping key that
// is a sequence or a mapping, after the line and what the key is.
const yamlNotScalarKeyWords = "; only scalar keys (text, numbers, booleans) can be read"

// yamlFirstNotScalarKey is the first mapping key under n, in the order the
// document is written, that is a sequence or a mapping or an alias of one,
// and nil when there is none: found here apart from the decoder, which
// looks for it as it looks through the document for other things.
func yamlFirstNotScalarKey(n *yaml.Node) *yaml.Node {
	for i, child := range n.Content {
		kind := child.Kind
		if kind == yaml.AliasNode && child.Alias != nil {
			kind = child.Alias.Kind
		}
		if n.Kind == yaml.MappingNode && i%2 == 0 && (kind == yaml.SequenceNode || kind == yaml.MappingNode) {
			return child
		}
		if child.Kind != yaml.AliasNode {
			if key := yamlFirstNotScalarKey(child); key != nil {
				return key
			}
		}
	}
	return nil
}

// yamlNotScalarKeyText is the error a document is refused with for key, a
// key that is a sequence or a mapping or an alias of one, written out here
// apart from the decoder, and the text that failure is recognised by.
func yamlNotScalarKeyText(key *yaml.Node) (text, same string) {
	what := map[yaml.Kind]string{yaml.SequenceNode: "a sequence", yaml.MappingNode: "a mapping"}[key.Kind]
	if key.Kind == yaml.AliasNode {
		what = "an alias of " + map[yaml.Kind]string{yaml.SequenceNode: "a sequence", yaml.MappingNode: "a mapping"}[key.Alias.Kind]
	}
	return fmt.Sprintf("yaml: the mapping key at line %d is %s%s", key.Line, what, yamlNotScalarKeyWords),
		"yaml: the mapping key at line # is " + what + yamlNotScalarKeyWords
}

// yamlNotScalarKeyLines adds to own the lines of the keys under n that are
// a sequence or a mapping, and to aliased, for the keys that are an alias of
// one, the line of what the alias stands for: where the library says such a
// key is.
func yamlNotScalarKeyLines(n *yaml.Node, own, aliased map[int]bool) {
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			switch {
			case child.Kind == yaml.SequenceNode || child.Kind == yaml.MappingNode:
				own[child.Line] = true
			case child.Kind == yaml.AliasNode && child.Alias != nil && child.Alias.Kind != yaml.ScalarNode:
				aliased[child.Alias.Line] = true
			}
		}
		if child.Kind != yaml.AliasNode {
			yamlNotScalarKeyLines(child, own, aliased)
		}
	}
}

// yamlOfAKeyProblem is the problems the library lists for a key that is a
// sequence or a mapping: one of no text written twice, and one decoded into
// text.
var yamlOfAKeyProblem = regexp.MustCompile("^  line ([0-9]+): (?:mapping key \"\" already defined at line ([0-9]+)|cannot unmarshal !!(?:seq|map|[^ ]+ ``) into string)$")

// yamlOfAKey reports whether err is an error the library refused the
// document under root with for a key that is a sequence or a mapping, read
// from its text here apart from the decoder: its words for a key that is no
// key, its panic in a merge, and a list with a problem of such a key, on the
// lines of such keys.
func yamlOfAKey(root *yaml.Node, err error) bool {
	if err == nil || root == nil || yamlFirstNotScalarKey(root) == nil {
		return false
	}
	text := err.Error()
	if strings.HasPrefix(text, "yaml: invalid map key: ") || strings.HasPrefix(text, "the YAML library failed on the document: ") {
		return true
	}
	listed, ok := strings.CutPrefix(text, "yaml: unmarshal errors:")
	if !ok {
		return false
	}
	own, aliased := map[int]bool{}, map[int]bool{}
	yamlNotScalarKeyLines(root, own, aliased)
	for _, problem := range strings.Split(listed, "\n")[1:] {
		found := yamlOfAKeyProblem.FindStringSubmatch(problem)
		if found == nil {
			continue
		}
		later, _ := strconv.Atoi(found[1])
		earlier, _ := strconv.Atoi(found[2])
		// A key written twice is two that are sequences, or mappings; an
		// alias is told apart by its anchor's name.
		if found[2] != "" && own[later] && own[earlier] || found[2] == "" && (own[later] || aliased[later]) {
			return true
		}
	}
	return false
}

// yamlKeyRefusalNow is what a document with a mapping key that is a
// sequence or a mapping is refused with since such a key is refused in its
// own words, for an oracle that tells what decoding the document came to
// before: was, unless the document has such a key and was refused for it.
// A document that decoded, and one refused for anything else, are left as
// they were.
func yamlKeyRefusalNow(body []byte, was error) error {
	root, err := yamlDocumentOf(body)
	if err != nil || !yamlOfAKey(root, was) {
		return was
	}
	text, same := yamlNotScalarKeyText(yamlFirstNotScalarKey(root))
	return model.SameFailureAs(errors.New(text), same)
}

// keyRefusalNow is yamlKeyRefusalNow for the outcome of decoding the parsed
// document root, which may have been the library failing outright.
func (o yamlOutcome) keyRefusalNow(root *yaml.Node) yamlOutcome {
	if o.failed == nil && !yamlOfAKey(root, o.err) || yamlFirstNotScalarKey(root) == nil {
		return o
	}
	text, same := yamlNotScalarKeyText(yamlFirstNotScalarKey(root))
	return yamlOutcome{err: model.SameFailureAs(errors.New(text), same)}
}

// yamlRefusalBefore is the error a document with keys written twice, the
// way refused without the library, was refused with before a key that is a
// sequence or a mapping was refused in its own words.
func yamlRefusalBefore(root *yaml.Node, large int) error {
	learnt := yamlLearnt{large: large}
	learnt.learn(root, true)
	return learnt.refusal(root)
}

// A mapping key that is a sequence or a mapping, or an alias of one, is
// refused in words that say so and where, as the first such key in the
// document: two different ones in a mapping were refused as one key written
// twice, `mapping key "" already defined`, for the library tells keys apart
// by their text and these have none; one alone, or the same one twice, in
// the library's words of its own types, `invalid map key: []interface
// {}{"a", "b"}`, with no line; and one in a mapping merged into another the
// library panicked on. A sequence tagged as text is a sequence still; a key
// beside a large mapping, which the walk decodes, and beside keys written
// twice in a large mapping, which are refused without the library, is
// refused the same; a document nested too deep is refused for that first,
// as before.
func TestAYAMLMappingKeyThatIsASequenceOrAMappingIsRefusedForWhatItIs(t *testing.T) {
	const sequence, mapping = "a sequence", "a mapping"
	large := manyYAMLKeys(129)
	for _, tc := range []struct {
		document, what string
		line           int
	}{
		{"? [a, b]\n: 1\n? [c, d]\n: 2\n", sequence, 1},
		{"? {x: 1}\n: 1\n? {y: 2}\n: 2\n", mapping, 1},
		{"{[a]: 1, [b]: 2}\n", sequence, 1},
		{"? [a, b]\n: 1\n", sequence, 1},
		{"? {x: 1}\n: 1\n", mapping, 1},
		{"? [a, b]\n: 1\n? [a, b]\n: 2\n", sequence, 1},
		{"? []\n: 1\n", sequence, 1},
		{"x: 1\ny: 2\n? {}\n: 1\n", mapping, 3},
		{"top:\n  nested:\n    ? [a]\n    : 1\n", sequence, 3},
		{"- 1\n- {? [a] : 1}\n", sequence, 2},
		{"a: &s [1]\nb:\n  ? *s\n  : 2\n", "an alias of " + sequence, 3},
		{"a: &m {k: v}\n? *m\n: 2\n", "an alias of " + mapping, 2},
		{"? !!str [a]\n: 1\nb: 2\n", sequence, 1},
		{"a: 1\n2: 3\n<<: {[x]: 1}\n", sequence, 3},
		{"2: 3\n<<: {{k: v}: 1}\n", mapping, 2},
		{"? {? [inner] : 1}\n: 1\n", mapping, 1},
		{"first: [1]\nkeys:\n  ? [a]\n  : 1\n  ? {b: 2}\n  : 2\n", sequence, 3},
		{large + "? [a]\n: 1\n", sequence, 130},
		{large + "b: 1\nb: 2\n? {m: 1}\n: 1\n? {n: 2}\n: 2\n", mapping, 132},
	} {
		v, err := decodeYAML([]byte(tc.document))
		want := fmt.Sprintf("yaml: the mapping key at line %d is %s%s", tc.line, tc.what, yamlNotScalarKeyWords)
		if err == nil || err.Error() != want {
			t.Errorf("%.200q decodes into %v, %v; want it refused with %q", tc.document, v, err, want)
			continue
		}
		if same, want := model.SameFailureText(err), "yaml: the mapping key at line # is "+tc.what+yamlNotScalarKeyWords; same != want {
			t.Errorf("%.200q: the failure is recognised by %q, want %q", tc.document, same, want)
		}
	}
	deep := strings.Repeat("[", MaxDepth) + "{[a]: 1}" + strings.Repeat("]", MaxDepth)
	if _, err := decodeYAML([]byte(deep)); err == nil || model.SameFailureText(err) != yamlTooDeepText {
		t.Errorf("a key that is a sequence nested too deep is refused with %.300v, want it refused for its depth", err)
	}
}

// The failure of a key that is a sequence or a mapping is one to the log
// wherever in the document the key is, on its first line or another, and
// whatever it holds; a key that is a mapping is another failure, and so is
// an alias of a sequence.
func TestAYAMLKeyThatIsNoScalarIsOneFailureWhereverItIs(t *testing.T) {
	same := func(document string) string {
		_, err := decodeYAML([]byte(document))
		return model.SameFailureText(err)
	}
	one := same("? [a]\n: 1\n")
	for _, document := range []string{"x: 1\n? [a]\n: 1\n", "x: 1\ny: 2\nz: 3\n\n\n? [b, c, d]\n: 1\n", "{a: 1, [x]: 2}\n", manyYAMLKeys(200) + "? [q]\n: 1\n"} {
		if got := same(document); got != one {
			t.Errorf("%.200q is recognised by %q, want %q", document, got, one)
		}
	}
	for _, document := range []string{"? {a: 1}\n: 1\n", "a: &s [1]\n? *s\n: 1\n"} {
		if got := same(document); got == one {
			t.Errorf("%q is recognised as the failure of a key that is a sequence, %q", document, got)
		}
	}
}
