package fetch

import (
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// How a request recorded at its own place in the trace (TracedAt) ended,
// for the types whose requests may be sent at once: kubernetes, icmp's
// all_addresses, ntp's servers and tcp's ports.

// Outcome records how the request ended, as TraceOutcome does, and that it
// failed, as TraceFailedOutcome does, unless its end is recorded already.
func (a TracedAt) Outcome(outcome string, failed bool) {
	a.edit(func(r *TracedRequest) {
		if r.Outcome == "" {
			r.Outcome, r.Duration = model.CutTo(outcome, model.MaxFailureBytes, false), time.Since(r.started)
			r.Failed = failed
		}
	})
}

// Traced says whether the request is recorded: false when the trip records
// none.
func (a TracedAt) Traced() bool { return a.t != nil }
