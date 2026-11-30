package decode

import (
	"bytes"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// loneCarriageReturnsAsLineFeeds is body from the byte at from on with every
// carriage return that no line feed follows written as a line feed.
func loneCarriageReturnsAsLineFeeds(body string, from int) string {
	rest := strings.ReplaceAll(body[from:], "\r\n", "\x00")
	return body[:from] + strings.ReplaceAll(strings.ReplaceAll(rest, "\r", "\n"), "\x00", "\r\n")
}

// A quoted field left open in a body whose lines end with a carriage return
// alone fails with the error the same body gives with line feeds: the line
// the body ends on and the column there, where it named the field's own line
// and, as the column, how far the end of the body was from it. That is so
// with a carriage return as the body's last byte and without one, in a body
// whose only lone carriage return is its last byte, with a doubled quote
// after the open one, after a bare quote that has the body read leniently,
// under trim_space with blanks before the quote, and with a tab as the
// delimiter.
func TestCSVQuoteLeftOpenFailsAsWithLineFeeds(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		cfg        model.CSVConfig
		want       string
	}{
		{name: "lines after it", body: "h,k\ra,b\rc,\"d\re,f\rg,h\r",
			want: `CSV decode: record on line 3; parse error on line 5, column 5: extraneous or missing " in quoted-field`},
		{name: "and no carriage return at the end", body: "h,k\ra,b\rc,\"d\re,f\rg,h",
			want: `CSV decode: record on line 3; parse error on line 5, column 4: extraneous or missing " in quoted-field`},
		{name: "on the last line", body: "host,used\rweb01,72\rdb1,\"5\r",
			want: `CSV decode: parse error on line 3, column 8: extraneous or missing " in quoted-field`},
		{name: "the only carriage return is the last byte", body: "h,k\na,\"b\r",
			want: `CSV decode: parse error on line 2, column 6: extraneous or missing " in quoted-field`},
		{name: "a doubled quote after it closes nothing", body: "h,k\rc,\"d \"\"e\"\"\rf,g\r",
			want: `CSV decode: record on line 2; parse error on line 3, column 5: extraneous or missing " in quoted-field`},
		{name: "after a bare quote", body: "h,k\r5\" disk,b\rc,\"d\re,f\rg,h\r",
			want: `CSV decode: record on line 3; parse error on line 5, column 5: extraneous or missing " in quoted-field`},
		{name: "mixed with CRLF and line feeds", body: "h,k\r\na,b\rc,\"d\r\ne,f\ng,h\r",
			want: `CSV decode: record on line 3; parse error on line 5, column 5: extraneous or missing " in quoted-field`},
		{name: "under trim_space, after blanks", body: "h,k\ra,b\rc,  \"d\re,f\rg,h\r", cfg: model.CSVConfig{TrimSpace: true},
			want: `CSV decode: record on line 3; parse error on line 5, column 5: extraneous or missing " in quoted-field`},
		{name: "with tabs under trim_space", body: "h\tk\ra\tb\rc\t \"d\re\tf\rg\th\r", cfg: model.CSVConfig{Delimiter: "\t", TrimSpace: true},
			want: `CSV decode: record on line 3; parse error on line 5, column 5: extraneous or missing " in quoted-field`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodedCSV(t, tc.body, tc.cfg)
			if err == nil || err.Error() != tc.want {
				t.Errorf("%q failed with %v, want %s", tc.body, err, tc.want)
			}
			twin := loneCarriageReturnsAsLineFeeds(tc.body, 0)
			if _, twinErr := decodedCSV(t, twin, tc.cfg); twinErr == nil || err == nil || twinErr.Error() != err.Error() {
				t.Errorf("%q failed with %v, and with line feeds, %q, with %v", tc.body, err, twin, twinErr)
			}
		})
	}
}

// A body with a quoted field left open is copied once for its carriage
// returns, as any body with one that ends a record is, whether the field is
// open on the first line or after lines that were copied for already; and a
// body that ends its last line with the only lone carriage return it has,
// after quoted fields that are closed, is still handed on as it is.
func TestCSVQuoteLeftOpenCostsOneCopy(t *testing.T) {
	const rows = 2000
	for name, tc := range map[string]struct {
		body   []byte
		copies float64
	}{
		"open on the first line":        {body: append([]byte("\"open,"), bytes.Repeat([]byte("web01,eu west,72\r"), rows)...), copies: 1},
		"open after lines ended by one": {body: append(bytes.Repeat([]byte("web01,\"eu\rwest\",72\r"), rows), "web02,\"eu,5\rweb03,eu,6\r"...), copies: 1},
		"closed, and one as the last":   {body: append(bytes.Repeat([]byte("web01,\"eu\rwest\",72\r\n"), rows), "web02,\"eu\",5\r"...)},
	} {
		for _, trim := range []bool{false, true} {
			var out []byte
			allocations := alloctest.AllocsAtMost(5, tc.copies, func() { out = carriageReturnsAsLineEnds(tc.body, ',', trim) })
			if allocations != tc.copies {
				t.Errorf("%s, trim_space %v: %v allocations, want %v", name, trim, allocations, tc.copies)
			}
			if copied := &out[0] != &tc.body[0]; copied != (tc.copies > 0) {
				t.Errorf("%s, trim_space %v: copied %v", name, trim, copied)
			}
		}
	}
}

// A quoted field left open on line 3 of a body of carriage return lines and
// on line 7 of another is one failure to the log, though each error names
// its lines, the record's and the one the body ends on; a value past the
// header's last column is another.
func TestCSVQuoteLeftOpenIsOneFailureWhereverItIs(t *testing.T) {
	failure := func(body string) error {
		t.Helper()
		_, err := decodedCSV(t, body, model.CSVConfig{})
		if err == nil {
			t.Fatalf("%q decoded", body)
		}
		return err
	}
	a, b := failure("h,k\ra,b\rc,\"d\re,f\rg,h\r"), failure("h,k\ra,b\ra,b\ra,b\ra,b\ra,b\rc,\"d\re,f\r")
	other := failure("h,k\ra,b\rc,d,e\r")
	if !strings.Contains(a.Error(), "record on line 3; parse error on line 5, column 5") || !strings.Contains(b.Error(), "record on line 7; parse error on line 8, column 5") {
		t.Errorf("the failures are\n%v\n%v", a, b)
	}
	if model.SameFailureText(a) != model.SameFailureText(b) || model.SameFailureText(a) != `CSV decode: parse error: extraneous or missing " in quoted-field` {
		t.Errorf("the failures\n%v\n%v\nare recognised by\n%s\n%s\nwant one text without a line", a, b, model.SameFailureText(a), model.SameFailureText(b))
	}
	if model.SameFailureText(other) == model.SameFailureText(a) {
		t.Errorf("%v and %v are recognised as one, by %s", a, other, model.SameFailureText(a))
	}
}
