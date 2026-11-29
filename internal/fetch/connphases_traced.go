package fetch

import "context"

// ConnTimingOf is the connTiming ctx's dials are timed by, nil when none.
func ConnTimingOf(ctx context.Context) *connTiming {
	t, _ := ctx.Value(connTimingKey{}).(*connTiming)
	return t
}

// TraceNextPhases holds the phases of a connection just made for the next
// request recorded, the first sent on it, whose span then begins with them.
func TraceNextPhases(ctx context.Context, phases []TracedPhase) {
	if len(phases) == 0 {
		return
	}
	if t, ok := ctx.Value(requestTraceKey{}).(*RequestTrace); ok {
		t.mu.Lock()
		t.pending = phases
		t.mu.Unlock()
	}
}

// TraceAddPhases adds phases to the last request recorded, as a TLS
// handshake that STARTTLS began on the connection the request was sent
// on.
func TraceAddPhases(ctx context.Context, phases []TracedPhase) {
	if len(phases) == 0 {
		return
	}
	if t, ok := ctx.Value(requestTraceKey{}).(*RequestTrace); ok {
		t.mu.Lock()
		defer t.mu.Unlock()
		if n := len(t.requests); n > 0 {
			r := &t.requests[n-1]
			r.Phases = append(r.Phases, phases...)
			r.started = earlier(r.started, phases[0].Start)
		}
	}
}
