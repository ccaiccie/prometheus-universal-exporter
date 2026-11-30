package transform

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// labelNameVerdict is what the load says of a label name a series keeps, one
// neither transform.remove_labels nor rename_labels takes off: refused for
// its characters (TakesLabelName), then held to the exported name's checks.
func labelNameVerdict(x *model.Collector, name string) (taken bool, err error) {
	if !TakesLabelName(x, name) {
		return false, nil
	}
	return true, CheckExportedLabelName(x, name)
}

// A label name a series has before transform.remove_labels and rename_labels
// — a rule's label, a key of transform.labels — that one of them takes off is
// taken whatever its characters, and refused for nothing: the scrape escapes
// and validates the series after both, so the name is never exported. One
// neither takes off is checked as a name a series keeps is
// (labelNameVerdict), in the same words. Over the names of the tests above
// and generated ones, under every name_escaping, at limits from 0 to over
// the exported name's length, renamed, removed, renamed to, or none of
// these, more than a hundred names refused when kept are taken when taken
// off. A name of blanks alone is refused, taken off or not.
func TestALabelNameARenameOrRemovalTakesOffIsTakenWhateverItIs(t *testing.T) {
	names := []string{"a", "zone", "le", "__name__", "__x", "_x", "a.b", "a-b", "é", "1a", "a b", ".x", "..x", "__", " ", "\t", strings.Repeat("l", 200), strings.Repeat("é", 70), "a." + strings.Repeat("b", 190), strings.Repeat("l", 300)}
	alphabet := []string{"a", "_", "1", ".", "-", "é", " ", "Z"}
	for n := range 300 {
		var b strings.Builder
		for k := n; ; k /= len(alphabet) {
			b.WriteString(alphabet[k%len(alphabet)])
			if k < len(alphabet) {
				break
			}
		}
		names = append(names, b.String())
	}
	changed := 0
	for _, escaping := range []string{"", NameEscapingFail, NameEscapingUnderscores, NameEscapingValues} {
		for _, name := range names {
			exported := escapeName(name, escaping, false)
			for _, limit := range []int{0, 1, len(exported) - 1, len(exported), 200} {
				for _, settings := range []model.TransformConfig{
					{},
					{RenameLabels: map[string]string{name: "short"}},
					{RemoveLabels: []string{"other", name}},
					{RenameLabels: map[string]string{"other": name}},
					{RemoveLabels: []string{"other"}, RenameLabels: map[string]string{"x": "y"}},
					{Labels: map[string]string{name: "v"}, RemoveLabels: []string{name}},
				} {
					x := &model.Collector{Name: "c", NameEscaping: escaping, Transform: settings, Limits: model.Limits{MaxLabelNameLength: limit}}
					_, renamed := settings.RenameLabels[name]
					takenOff := renamed || slices.Contains(settings.RemoveLabels, name)
					keptTaken, keptErr := labelNameVerdict(x, name)
					taken := TakesLabelNameBeforeRenames(x, name)
					var err error
					if taken {
						err = CheckLabelNameBeforeRenames(x, name)
					}
					switch {
					case !takenOff || strings.TrimSpace(name) == "":
						if taken != keptTaken || fmt.Sprint(err) != fmt.Sprint(keptErr) {
							t.Errorf("%q under %q at %d with %+v: taken %v, %v; want taken %v, %v", name, escaping, limit, settings, taken, err, keptTaken, keptErr)
						}
					case !taken || err != nil:
						t.Errorf("%q under %q at %d with %+v, which takes it off: taken %v, %v", name, escaping, limit, settings, taken, err)
					case !keptTaken || keptErr != nil:
						changed++
					}
				}
			}
		}
	}
	if changed < 100 {
		t.Errorf("%d names refused when kept are taken when taken off", changed)
	}
}
