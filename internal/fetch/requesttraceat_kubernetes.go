package fetch

// What a kubernetes collector records of each request at its own place in
// the trace (TracedAt) that no other type does; its requests are sent at
// once. The phases, which an HTTP trip records too, are in requesttrace.go,
// and how a request ended is in requesttraceat.go.

// RecordSpanID records the span id the request was sent under (TraceSpanID).
func (a TracedAt) RecordSpanID(span [8]byte) {
	if span != [8]byte{} {
		a.edit(func(r *TracedRequest) { r.SpanID = span })
	}
}

// RecordWait records the wait before the request was asked for again (traceWait).
func (a TracedAt) RecordWait(wait string) {
	a.edit(func(r *TracedRequest) { r.Wait = joinWaits(r.Wait, wait) })
}

// Answer records the answer's status code, 0 for none, and which attempt
// the request is, from 0, as an HTTP request's are recorded.
func (a TracedAt) Answer(status, attempt int) {
	a.edit(func(r *TracedRequest) { r.Status, r.Attempt = status, attempt })
}
