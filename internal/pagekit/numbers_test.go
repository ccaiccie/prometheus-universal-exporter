package pagekit

import "testing"

// A rate is a plain number to three decimal places at most, however large,
// and a share a percentage to one.
func TestARateAndAShareAreWrittenPlainly(t *testing.T) {
	for v, want := range map[float64]string{1500: "1500", 2.5: "2.5", 1.0 / 3: "0.333", 125000: "125000"} {
		if got := Rate(v); got != want {
			t.Errorf("rate %v is %q, want %q", v, got, want)
		}
	}
	if got := Percent(0.125); got != "12.5%" {
		t.Errorf("percent 0.125 is %q", got)
	}
}
