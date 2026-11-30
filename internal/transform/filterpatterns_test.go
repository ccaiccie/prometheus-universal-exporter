package transform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"gopkg.in/yaml.v3"
)

// passthroughOf is a prometheus collector without rules, which passes on the
// series include and exclude pick.
func passthroughOf(include, exclude []string) *model.Collector {
	return &model.Collector{Name: "node", Transform: model.TransformConfig{Type: "prometheus", Include: include, Exclude: exclude}}
}

// passedThrough are the names of the series a pass-through keeps of those
// named.
func passedThrough(t *testing.T, c *model.Collector, names ...string) []string {
	t.Helper()
	in := model.MetricSet{}
	for _, name := range names {
		in.Metrics = append(in.Metrics, model.Metric{Name: name, Type: model.GaugeMetricType, Value: 1})
	}
	set, _, err := applyPrometheusTransform(context.Background(), in, c, c.Transform, nil)
	if err != nil {
		t.Fatal(err)
	}
	kept := []string{}
	if set != nil {
		for _, m := range set.Metrics {
			kept = append(kept, m.Name)
		}
	}
	return kept
}

// An entry of transform.include or transform.exclude is a regular expression
// matched against a metric's name, anywhere in it, and the empty one matches
// every name. exclude: [""] loaded, and dropped every series of the target
// without a word; include: [""] loaded and kept every one, a filter that
// filters nothing. Neither can be meant, so the load refuses the entry,
// naming the collector and the key and saying what to write for either
// meaning: .* matches every name, and the key left out filters nothing.
func TestAnEmptyEntryOfIncludeOrExcludeIsRefused(t *testing.T) {
	for key, c := range map[string]*model.Collector{"include": passthroughOf([]string{""}, nil), "exclude": passthroughOf(nil, []string{""})} {
		want := fmt.Sprintf(`collector "node" transform.%s has an entry that is the empty string; an entry is a regular expression matched against a metric's name as the target gives it, anywhere in it, so the empty one matches every name: write '.*' to match every name, or leave transform.%s out to filter nothing`, key, key)
		if err := CheckTransformSettings(c); err == nil || err.Error() != want {
			t.Errorf("transform.%s: [\"\"]: %v\nwant %s", key, err, want)
		}
	}
	// An entry among others is refused all the same, once for each, and the
	// entries beside it are still checked.
	err := CheckTransformSettings(passthroughOf([]string{"^up$", "", "("}, []string{"", ""}))
	var problems model.Problems
	if !errors.As(err, &problems) || len(problems) != 4 {
		t.Fatalf("three empty entries and one that does not compile: %v", err)
	}
	for i, want := range []string{"transform.include has an entry that is the empty string", `transform.include "("`, "transform.exclude has an entry that is the empty string", "transform.exclude has an entry that is the empty string"} {
		if !strings.Contains(problems[i].Error(), want) {
			t.Errorf("problem %d is %v, want %s", i+1, problems[i], want)
		}
	}
	// What the message says to write does what it says: .* is every name,
	// and no key at all is no filter.
	names := []string{"up", "node_load1", "process_cpu_seconds_total"}
	for name, test := range map[string]struct {
		c    *model.Collector
		want []string
	}{
		"exclude: ['.*']": {passthroughOf(nil, []string{".*"}), []string{}},
		"include: ['.*']": {passthroughOf([]string{".*"}, nil), names},
		"neither":         {passthroughOf(nil, nil), names},
		"include: [load]": {passthroughOf([]string{"load"}, nil), []string{"node_load1"}},
		"exclude: ['^n']": {passthroughOf(nil, []string{"^n"}), []string{"up", "process_cpu_seconds_total"}},
	} {
		if err := CheckTransformSettings(test.c); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := passedThrough(t, test.c, names...); !slices.Equal(got, test.want) {
			t.Errorf("%s passes on %v, want %v", name, got, test.want)
		}
	}
}

// An entry of nothing but blanks is a regular expression too, one that
// matches only the names that hold those blanks, which a UTF-8 name may:
// include: ["  "] loaded, and the pass-through then exported nothing, with
// no error. Written as bare blanks the entry is a slip — an empty string
// that picked up spaces, a template that filled in nothing — so the load
// refuses it, with every blank strings.TrimSpace takes off, and says how a
// pattern that means a blank is written: '[ ]' or '\x20', which compile and
// match the names with a space in them and no other.
func TestAnEntryOfIncludeOrExcludeThatIsNothingButBlanksIsRefused(t *testing.T) {
	for _, entry := range []string{" ", "  ", "\t", " \t\r\n", "\u00A0", "\u0085", "\u3000 ", "\u2028"} {
		for key, c := range map[string]*model.Collector{"include": passthroughOf([]string{entry}, nil), "exclude": passthroughOf(nil, []string{entry})} {
			want := fmt.Sprintf(`collector "node" transform.%s entry %q is nothing but blanks; an entry is a regular expression matched against a metric's name as the target gives it, anywhere in it, so this one matches only the names that hold these blanks: write the pattern that was meant, or, for one that does mean a blank, '[ ]' or '\x20' in single quotes, or leave transform.%s out to filter nothing`, key, entry, key)
			if err := CheckTransformSettings(c); err == nil || err.Error() != want {
				t.Errorf("transform.%s: [%q]: %v\nwant %s", key, entry, err, want)
			}
		}
	}
	// A blank among other characters is a pattern like any other, and so
	// is a character that only looks like a blank.
	names := []string{"disk free", "diskfree", "disk  free", "disk\tfree"}
	for entry, want := range map[string][]string{
		"[ ]": {"disk free", "disk  free"}, `\x20`: {"disk free", "disk  free"}, `\x20{2}`: {"disk  free"}, "k f": {"disk free"}, " free": {"disk free", "disk  free"},
		`\s`: {"disk free", "disk  free", "disk\tfree"}, `\t`: {"disk\tfree"}, "\u200B": {}, "\uFEFF": {},
	} {
		c := passthroughOf([]string{entry}, nil)
		if err := CheckTransformSettings(c); err != nil {
			t.Errorf("include: [%q]: %v", entry, err)
			continue
		}
		if got := passedThrough(t, c, names...); !slices.Equal(got, want) {
			t.Errorf("include: [%q] passes on %q, want %q", entry, got, want)
		}
	}
	// The message says single quotes: there YAML leaves \x20 as the four
	// characters the regular expression reads, and '[ ]' as text; in double
	// quotes "\x20" is the blank itself, and is refused as one.
	var written struct {
		Include []string `yaml:"include"`
	}
	if err := yaml.Unmarshal([]byte(`include: ['[ ]', '\x20', "\x20"]`), &written); err != nil || !slices.Equal(written.Include, []string{"[ ]", `\x20`, " "}) {
		t.Fatalf("YAML reads the entries as %q: %v", written.Include, err)
	}
	var problems model.Problems
	if err := CheckTransformSettings(passthroughOf(written.Include, nil)); errors.As(err, &problems) || err == nil || !strings.Contains(err.Error(), `transform.include entry " " is nothing but blanks`) {
		t.Fatalf("of the three, the one in double quotes alone is refused: %v", err)
	}
}

// Every blank strings.TrimSpace takes off makes an entry that is refused,
// alone and beside another blank, and no other character does. Under the
// race detector every blank and every character of ASCII is tried still,
// and one in five of the others that a run without it tries.
func TestEveryBlankMakesAnEntryThatIsRefused(t *testing.T) {
	blanks := 0
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF || !unicode.IsSpace(r) && r > 0x3000 && r%97 != 0 {
			continue
		}
		if raceDetector && !unicode.IsSpace(r) && r > unicode.MaxASCII && r%5 != 0 {
			continue
		}
		for _, entry := range []string{string(r), string(r) + " ", "a" + string(r)} {
			// A character a regular expression reads as more than itself
			// may not compile; only whether the entry is refused as empty
			// or as blanks is asked.
			err := CheckTransformSettings(passthroughOf([]string{entry}, nil))
			refused := err != nil && strings.Contains(err.Error(), "is nothing but blanks")
			if want := strings.TrimSpace(entry) == ""; refused != want {
				t.Errorf("include: [%q] (U+%04X): refused as blanks: %v, want %v: %v", entry, r, refused, want, err)
			}
		}
		if unicode.IsSpace(r) {
			blanks++
		}
	}
	if blanks != 25 {
		t.Fatalf("%d blanks were tried", blanks)
	}
}
