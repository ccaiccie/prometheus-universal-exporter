package config

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// The schema's rule for a label's expression refuses exactly what the loader
// refuses of it: over every character there is, the pattern under not takes
// the character alone, twice, and beside a space when strings.TrimSpace
// leaves nothing of it, and never the text with a letter in it or the empty
// text, which is the key left out. As the pattern of a value_map's keys, it
// is written for Go and for JavaScript alike.
func TestTheLabelExpressionPatternTakesWhatIsNothingButBlanks(t *testing.T) {
	rule := onlyBlanks()
	if rule["type"] != "string" {
		t.Fatalf("the rule is of %v", rule["type"])
	}
	pattern := regexp.MustCompile(rule["pattern"].(string))
	blanks, texts := 0, 0
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		if unicode.IsSpace(r) {
			blanks++
		} else if r > 0x3000 && r%97 != 0 {
			// Past the last blank, one character in 97 is tried.
			continue
		}
		for _, text := range []string{string(r), string(r) + string(r), " " + string(r), string(r) + "\n", string(r) + ".l", ".l" + string(r), " " + string(r) + "l" + string(r)} {
			texts++
			if got, want := pattern.MatchString(text), strings.TrimSpace(text) == ""; got != want {
				t.Errorf("%q (U+%04X): the pattern takes it: %v; TrimSpace leaves nothing of it: %v", text, r, got, want)
			}
		}
	}
	if blanks != 25 || texts < 100000 {
		t.Fatalf("%d blanks and %d texts were tried", blanks, texts)
	}
	for _, text := range []string{"", ".l", " .l ", "1", "\u200B", "\uFEFF", "\u180E", " \u200B "} {
		if pattern.MatchString(text) {
			t.Errorf("%q is taken for blanks", text)
		}
	}
	for _, escape := range regexp.MustCompile(`\\.`).FindAllString(rule["pattern"].(string), -1) {
		if !slices.Contains([]string{`\t`, `\n`, `\v`, `\f`, `\r`, `\x`}, escape) {
			t.Errorf("the pattern has the escape %s, which Go and JavaScript may not read alike", escape)
		}
	}
	// The rule is on the label's expression, in the configuration's schema
	// and in a collector file's, and leaves the key the types it took.
	for name, schema := range map[string]map[string]any{"the configuration": configSchema(), "a collector file": collectorFileSchema()} {
		node := schema
		for _, key := range []string{"collectors", "metrics", "labels"} {
			node = node["properties"].(map[string]any)[key].(map[string]any)["items"].(map[string]any)
		}
		expression := node["properties"].(map[string]any)["expression"].(map[string]any)
		if !reflect.DeepEqual(expression["not"], rule) || !reflect.DeepEqual(expression["type"], []string{"string", "number", "boolean"}) {
			t.Errorf("%s: a label's expression is described as %v", name, expression)
		}
		if value := node["properties"].(map[string]any)["value"].(map[string]any); value["not"] != nil || value["pattern"] != nil {
			t.Errorf("%s: a label's value is held to %v", name, value)
		}
	}
}
