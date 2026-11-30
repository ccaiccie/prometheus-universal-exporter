package transform

import (
	"fmt"
	"slices"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// In a table of more columns than an error lists, the column that is the
// one asked for in another case, or with blanks around its name, was among
// those cut off: a rule naming Used was shown twelve names from the start of
// the alphabet and "and 10 more", with used among the ten. Such names come
// first now, in their order, and the others after them as before, the list
// cut where it was.
func TestCSVErrorListsTheColumnNearTheOneAskedForFirst(t *testing.T) {
	wide := map[string]any{"used": "1", "zone": "1"}
	// Names with a blank before and after, as a header read without
	// trim_space leaves them.
	const blankBefore, blankAfter = " " + "used", "used" + " "
	for i := range 20 {
		wide[fmt.Sprintf("attr%02d", i)] = "1"
	}
	const attrs = `"attr00", "attr01", "attr02", "attr03", "attr04", "attr05", "attr06", "attr07", "attr08", "attr09", "attr10"`
	for name, tc := range map[string]struct {
		rows   []any
		column string
		want   string
	}{
		"another case in a wide table": {rows: []any{wide}, column: "Used",
			want: `whose columns are "used", ` + attrs + ` and 10 more; column names are matched exactly`},
		"no such name in a wide table": {rows: []any{wide}, column: "usage",
			want: `whose columns are ` + attrs + `, "attr11" and 10 more; column names are matched exactly`},
		"blanks around the name": {rows: []any{map[string]any{"host": "a", blankBefore: "1", "zone": "b"}}, column: "used",
			want: `whose columns are " used", "host", "zone"; column names are matched exactly`},
		"blanks around the name asked for": {rows: []any{map[string]any{"host": "a", "used": "1", "zone": "b"}}, column: " Used ",
			want: `whose columns are "used", "host", "zone"; column names are matched exactly`},
		"several such names": {rows: []any{map[string]any{"host": "a", "USED": "1", blankAfter: "2", "zone": "b", "Used": "3"}}, column: "used",
			want: `whose columns are "USED", "Used", "used ", "host", "zone"; column names are matched exactly`},
		"the only column": {rows: []any{map[string]any{"Used": "1"}}, column: "used",
			want: `whose only column is "Used"; column names are matched exactly`},
		"beside rows read by number": {rows: []any{map[string]any{"a": "1", "Used": "1"}, []any{"1", "2", "3"}}, column: "used",
			want: `whose columns are "Used", "a", and whose longest row has 3 columns, read by number from 1 to 3; column names are matched exactly`},
	} {
		run := transformCSVRows(t, tc.rows, "", model.MetricRule{Name: "m", Expression: tc.column})
		if want := fmt.Sprintf(`m: %d failed, %d missing, logged: CSV column %q is not in the response, %s`, len(tc.rows), len(tc.rows), tc.column, tc.want); run.err != nil || !slices.Equal(run.failures, []string{want}) {
			t.Errorf("%s: %q, %v; want %s", name, run.failures, run.err, want)
		}
	}
	// One response's list is made for each column asked after, and that of
	// a column with no such name once for them all.
	columns := csvColumns{rows: []any{wide}}
	for column, want := range map[string]string{
		"Used":  `whose columns are "used", ` + attrs + ` and 10 more; column names are matched exactly`,
		"usage": `whose columns are ` + attrs + `, "attr11" and 10 more; column names are matched exactly`,
		"ZONE":  `whose columns are "zone", ` + attrs + ` and 10 more; column names are matched exactly`,
		"other": `whose columns are ` + attrs + `, "attr11" and 10 more; column names are matched exactly`,
	} {
		if got := columns.notInResponse(column).err.Error(); got != fmt.Sprintf("CSV column %q is not in the response, %s", column, want) {
			t.Errorf("asked for %s after others: %s, want %s", column, got, want)
		}
	}
}
