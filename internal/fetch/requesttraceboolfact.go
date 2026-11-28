package fetch

// The request types whose spans tell a yes or a no make it with BoolFact;
// a build of none of them has no use for it.

// BoolFact makes a TraceFact of a yes or a no.
func BoolFact(key string, value bool) TraceFact {
	return TraceFact{Key: key, Kind: TraceFactBool, Bool: value}
}
