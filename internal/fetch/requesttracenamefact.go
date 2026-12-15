package fetch

// The request types whose spans tell a name of the exporter's vocabulary —
// a record type, a reply's type, a TLS version, why a port is not open —
// make it with NameFact; a build of none of them has no use for it.

// NameFact makes a TraceFact of a name the exporter chose, never of text
// the target sent.
func NameFact(key, name string) TraceFact {
	return TraceFact{Key: key, Kind: TraceFactName, Name: name}
}

// RPCFacts are the facts of a call of an RPC, as OpenTelemetry's
// conventions name them: rpc.system, such as grpc, rpc.service, the full
// name of the service, and rpc.method. Its span is named service/method.
func RPCFacts(system, service, method string) []TraceFact {
	return []TraceFact{NameFact("rpc.system", system), NameFact("rpc.service", service), NameFact("rpc.method", method)}
}
