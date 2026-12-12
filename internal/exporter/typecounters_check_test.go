package exporter

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// Every request type's own counter is named as a counter is, is told apart
// from the type's other families, has a help, has a label named as one is,
// not collector, exactly when it has values, each one once and none empty,
// and is in the table of SELF-METRICS.md with its type.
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
			case seen[family] || slices.Contains(rt.Families, family):
				t.Errorf("%s: %s is named twice", name, family)
			case !counterSuffix.MatchString(counter.Suffix) || counter.Label != "" && (!labelName.MatchString(counter.Label) || counter.Label == "collector"):
				t.Errorf("%s: %s is no counter's name, or its label %q no label's", name, family, counter.Label)
			case counter.Help == "" || (counter.Label == "") != (len(counter.Values) == 0):
				t.Errorf("%s: %s has no help, or a label without values", name, family)
			case slices.Contains(counter.Values, "") || len(slices.Compact(slices.Sorted(slices.Values(counter.Values)))) != len(counter.Values):
				t.Errorf("%s: %s has an empty value, or one twice: %q", name, family, counter.Values)
			case !strings.Contains(string(page), "| `"+name+"` | `"+family+"` |"):
				t.Errorf("%s: %s is not in the table of docs/SELF-METRICS.md", name, family)
			}
			seen[family] = true
		}
	}
}

// counterSuffix and labelName are what a counter's suffix and its label's
// name must match.
var (
	counterSuffix = regexp.MustCompile(`^[a-z][a-z0-9_]*_total$`)
	labelName     = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)
