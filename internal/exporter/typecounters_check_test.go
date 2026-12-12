package exporter

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// Every request type's own counter is named as a counter is, is told apart
// from the type's other families, has a help, has label values exactly
// when it has a label, and is in the table of SELF-METRICS.md with its
// type.
func TestEveryRequestTypesCounterIsWellFormedAndDocumented(t *testing.T) {
	page, err := os.ReadFile("../../docs/SELF-METRICS.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, rt := range fetch.RequestTypes {
		seen := map[string]bool{}
		for _, counter := range rt.Counters {
			family := typeCounterName(name, counter.Suffix)
			switch {
			case !strings.HasSuffix(counter.Suffix, "_total") || seen[family] || slices.Contains(rt.Families, family):
				t.Errorf("%s: %s is no counter's name, or named twice", name, family)
			case counter.Help == "" || (counter.Label == "") != (len(counter.Values) == 0):
				t.Errorf("%s: %s has no help, or a label without values", name, family)
			case !strings.Contains(string(page), "| `"+name+"` | `"+family+"` |"):
				t.Errorf("%s: %s is not in the table of docs/SELF-METRICS.md", name, family)
			}
			seen[family] = true
		}
	}
}
