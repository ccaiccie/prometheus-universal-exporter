package transform

import (
	"math"
	"strings"
)

// The request to a worker is written by pythonEncoder (pythonrequest.go)
// rather than by json.Marshal.

// requestTexts are strings of every kind a request holds, as a key, a value,
// a header, a body, a target or a script: what is written as it is, what is
// escaped, what is not UTF-8, and what is, or nearly is, the marker of a
// float that is not finite, which the request has always rewritten wherever
// it stood.
var requestTexts = []string{
	"", "plain", "id", "value", "a", "b", "items", "with space", `a "quoted" word and a \ backslash`, "<html>&amp;</html>",
	"line\nbreak\ttab\rreturn\bbell\ffeed", "\x00", "\x01\x02\x1f\x7f", "ünïcode 日本 \U0001F600", "\u2028 and \u2029", "\ufffd",
	"\xff\xfe not UTF-8", "\xe2\x82", "caf\xe9", "\xed\xa0\x80", "\xf4\x90\x80\x80", "a\xc3", "\xc3(",
	nonFiniteMarker + "NaN\x00", nonFiniteMarker + "+Inf\x00", nonFiniteMarker + "-Inf\x00",
	nonFiniteMarker + "NaN", nonFiniteMarker + "nan\x00", "x" + nonFiniteMarker + "NaN\x00", nonFiniteMarker + "NaN\x00x",
	`x"` + nonFiniteMarker + "NaN\x00", `"` + nonFiniteMarker + `+Inf` + "\x00" + `"`, `\u0000pue-nonfinite:NaN\u0000`, `"\u0000pue-nonfinite:NaN\u0000"`,
	"NaN", "Infinity", "-Infinity", "null", "true", "1e400", strings.Repeat("long ", 300),
}

// requestFloats are floats of every form json.Marshal writes: whole ones,
// which it writes without a point, those at the two ends where the exponent
// form starts, and those that are not finite.
var requestFloats = []float64{
	0, math.Copysign(0, -1), 1, -1, 1.5, 0.1, 100, 1e6, 123456789, 1e20, 1e21, 1.5e21, -1e21, 999999999999999900000, 1e-6, 0.000001234, 1e-7, 9.5e-7, 1e-9, 1.25e-10,
	1e22, 1e100, 1e-100, 1e300, 5e-324, math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64, 9007199254740993, 1.7976931348623157e308,
	math.NaN(), math.Inf(1), math.Inf(-1), 0.30000000000000004, 2.5e-5, 123456.789e3,
}
