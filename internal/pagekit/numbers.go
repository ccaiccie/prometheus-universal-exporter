package pagekit

import (
	"math"
	"strconv"
)

// Rate is a rate, such as requests a second, as the pages write one: a
// plain number to three decimal places at most, never in exponent form,
// so 1500 and not 1.5e+03.
func Rate(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) }

// Percent is a share, 0 to 1, as a percentage to one decimal place.
func Percent(share float64) string { return strconv.FormatFloat(share*100, 'f', 1, 64) + "%" }
