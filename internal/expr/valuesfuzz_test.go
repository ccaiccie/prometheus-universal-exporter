package expr

import (
	"math"
	"strings"
	"testing"
)

// FuzzValueParsersReadAnyText holds the readers of sizes, durations, times,
// percentages and quantities to any text: each reads a finite number or
// refuses the text, never panicking, and a duration with a minus is the
// negative of the one without
// (go test -run=^$ -fuzz=FuzzValueParsersReadAnyText ./internal/expr).
func FuzzValueParsersReadAnyText(f *testing.F) {
	for _, seed := range []string{"10 KiB", "1.5h30m", "1-02:03:04.5", "P1W2DT3H4M5.5S", "2026-12-15T10:00:00.123+02:00", "Tue, 15 Dec 2026 08:00:00 GMT", "55.12 %", "100m", "1e-3", ".5Ei"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		for name, parse := range map[string]func(string) (float64, error){
			"bytes": ParseBytes, "duration": ParseDuration, "time": ParseTime, "percent": ParsePercent, "quantity": ParseQuantity,
		} {
			if v, err := parse(text); err == nil && (math.IsNaN(v) || math.IsInf(v, 0)) {
				t.Fatalf("%s of %q is %v", name, text, v)
			}
		}
		s := trimValue(text)
		if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
			return
		}
		if v, err := ParseDuration(s); err == nil && goDurationSyntax.MatchString(s) {
			if negative, err := ParseDuration("-" + s); err != nil || negative != -v {
				t.Fatalf("duration %q is %v, and -%s is %v, %v", s, v, s, negative, err)
			}
		}
	})
}
