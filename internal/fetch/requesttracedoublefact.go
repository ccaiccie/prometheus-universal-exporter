package fetch

// The request types whose spans tell a number that is no integer, such as
// a time in seconds, make it with DoubleFact; a build of none of them has no
// use for it.

// DoubleFact makes a TraceFact of a floating-point number.
func DoubleFact(key string, value float64) TraceFact {
	return TraceFact{Key: key, Kind: TraceFactDouble, Double: value}
}
