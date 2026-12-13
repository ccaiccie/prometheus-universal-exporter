package fetch

import "context"

// ConnTimingOf is the ConnTiming ctx's dials are timed by, nil when none.
func ConnTimingOf(ctx context.Context) *ConnTiming {
	t, _ := ctx.Value(connTimingKey{}).(*ConnTiming)
	return t
}

// TraceNextPhases holds the phases of a connection just made for the next
// request recorded, the first sent on it, whose span then begins with them.
func TraceNextPhases(ctx context.Context, phases []TracedPhase) {
	if len(phases) == 0 {
		return
	}
	if t, ok := ctx.Value(RequestTraceKey{}).(*RequestTrace); ok {
		t.mu.Lock()
		t.pending = phases
		t.mu.Unlock()
	}
}

// TraceAddPhases adds phases to the last request recorded, as a TLS
// handshake that STARTTLS began on the connection the request was sent
// on. A request whose end is recorded already, as STARTTLS's is once its
// reply is read and before the handshake begins, is lengthened to the last
// phase's end, so its bar in a debug report's timeline, and its span, hold
// the phases under it.
func TraceAddPhases(ctx context.Context, phases []TracedPhase) {
	if len(phases) == 0 {
		return
	}
	if t, ok := ctx.Value(RequestTraceKey{}).(*RequestTrace); ok {
		t.mu.Lock()
		defer t.mu.Unlock()
		if n := len(t.requests); n > 0 {
			r := &t.requests[n-1]
			ended := r.Outcome != "" || r.Duration != 0
			end := r.started.Add(r.Duration)
			r.Phases = append(r.Phases, phases...)
			r.started = earlier(r.started, phases[0].Start)
			if ended {
				for _, p := range phases {
					if p.End.After(end) {
						end = p.End
					}
				}
				r.Duration = end.Sub(r.started)
			}
		}
	}
}
