package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// The forms a number is written in are read as the numbers they are:
// integers, decimals with or without digits on either side of the point,
// exponents, a leading sign, blanks around the text, NaN and the infinities
// in any case, an integer beyond what a float64 holds exactly as the nearest
// it has. Digits separated by underscores and hexadecimal floating-point, the
// two forms only Go writes, are text that is no number, as a hexadecimal,
// octal or binary integer always was; the Prometheus decoder refuses both as
// well. json.Number, which a JSON response's numbers are, is read alike.
func TestTheFormsANumberIsWrittenInAreReadAndGoSyntaxIsNot(t *testing.T) {
	for text, want := range map[string]float64{
		"42": 42, "-17": -17, "+7": 7, "007": 7, "3.14159": 3.14159, ".5": 0.5, "5.": 5, "-.5": -0.5,
		"1.5e3": 1500, "2E-3": 0.002, "6.02e+23": 6.02e23,
		"Inf": math.Inf(1), "+Inf": math.Inf(1), "-inf": math.Inf(-1), "Infinity": math.Inf(1), "-INFINITY": math.Inf(-1), "+infinity": math.Inf(1),
		"9007199254740993": 9007199254740992, "1e-400": 0,
	} {
		for _, value := range []any{text, " " + text + " ", "\t" + text + "\n", json.Number(text)} {
			if got, err := Number(value); err != nil || got != want {
				t.Errorf("Number(%#v): got %v, %v; want %v", value, got, err, want)
			}
		}
	}
	for _, text := range []string{"NaN", "nan", "NAN"} {
		if got, err := Number(text); err != nil || !math.IsNaN(got) {
			t.Errorf("Number(%q): got %v, %v; want NaN", text, got, err)
		}
	}
	for _, text := range []string{"1_000", "1_000.5", "1e1_0", "-1_0", "0x1p-2", "0X1P-2", "+0x1p4", "0x1.8p1", "0x_1p0", "0x1p99999", "1_0e999"} {
		want := fmt.Sprintf("value %q is not a number; map text to numbers with value_map", text)
		for _, value := range []any{text, " " + text + " ", json.Number(text)} {
			if got, err := Number(value); err == nil || err.Error() != want || got != 0 {
				t.Errorf("Number(%#v): got %v, %v; want %s", value, got, err, want)
			}
		}
		if got, err := ParseFloat(text); !errors.Is(err, strconv.ErrSyntax) || got != 0 {
			t.Errorf("ParseFloat(%q): got %v, %v; want strconv's syntax error", text, got, err)
		}
	}
	for _, text := range []string{"0x1F", "0o17", "0b101", "1,234", "85%", "12.5 MB", "true", "-", "+nan", "１２"} {
		if got, err := Number(text); err == nil || !strings.Contains(err.Error(), "is not a number; map text to numbers with value_map") {
			t.Errorf("Number(%q): got %v, %v; want it refused as no number", text, got, err)
		}
	}
	if _, err := Number("1e999"); err == nil || err.Error() != `value "1e999" is beyond the range of a 64-bit float` {
		t.Errorf("a number beyond a float64: %v", err)
	}
	if got, err := ParseFloat("1e999"); !errors.Is(err, strconv.ErrRange) || !math.IsInf(got, 1) {
		t.Errorf("ParseFloat of a number beyond a float64: %v, %v", got, err)
	}
}

// Reading a number allocates nothing, with the look for Go's forms as
// without it.
func TestReadingANumberAllocatesNothing(t *testing.T) {
	for _, text := range []string{"42", "-17.25", "6.02e+23", "123456789012345678901234567890", "NaN", "+Inf"} {
		if allocs := alloctest.AllocsAtMost(100, 0, func() {
			if _, err := ParseFloat(text); err != nil {
				t.Fatal(err)
			}
		}); allocs != 0 {
			t.Errorf("ParseFloat(%q) allocates %v times", text, allocs)
		}
	}
}
