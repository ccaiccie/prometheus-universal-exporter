package fetch

import (
	"math"
	"testing"
)

// PromText writes a family's lines and its samples as Prometheus text: the
// help and the label values escaped, braces only with labels, the values
// NaN and the infinities as Prometheus writes them, and a timestamp when
// one is given.
func TestPromTextWritesFamiliesAndSamples(t *testing.T) {
	var b PromText
	b.Family("x", "a \\ help\nline", "gauge")
	b.Family("y", "", "untyped")
	b.Sample("x", []Label{{"a", `q"uo\te` + "\n"}, {"b", ""}}, 0.25, 0)
	b.Sample("x", nil, math.NaN(), 1700000000000)
	b.Sample("x", nil, math.Inf(1), 0)
	b.Sample("x", nil, math.Inf(-1), 0)
	b.Sample("x", nil, 1e21, 0)
	want := `# HELP x a \\ help\nline
# TYPE x gauge
# TYPE y untyped
x{a="q\"uo\\te\n",b=""} 0.25
x NaN 1700000000000
x +Inf
x -Inf
x 1e+21
`
	if got := string(b.Bytes()); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// A comment keeps to one line whatever its text holds: a line feed, as a
// target's answer may put in it, is escaped, and cannot begin a sample.
func TestPromTextCommentStaysOneLine(t *testing.T) {
	var b PromText
	b.Comment("of x\nevil 1")
	if got, want := string(b.Bytes()), "# of x\\nevil 1\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
