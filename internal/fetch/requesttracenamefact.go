package fetch

// The request types whose spans tell a name of the exporter's vocabulary —
// a record type, a reply's type, a TLS version, why a port is not open —
// make it with NameFact; a build of none of them has no use for it.

// NameFact makes a TraceFact of a name the exporter chose, never of text
// the target sent.
func NameFact(key, name string) TraceFact {
	return TraceFact{Key: key, Kind: TraceFactName, Name: name}
}
