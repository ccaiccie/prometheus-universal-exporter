package fetch

import (
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// How a request recorded at its own place in the trace (TracedAt) ended,
// for the types whose requests may be sent at once, kubernetes, icmp's
// all_addresses, ntp's servers and tcp's ports, and for chrony's commands.

// Outcome records how the request ended, as TraceOutcome does, and that it
// failed, as TraceFailedOutcome does, unless its end is recorded already.
// It ends the request now, unless Answered ended it before.
func (a TracedAt) Outcome(outcome string, failed bool) {
	a.edit(func(r *TracedRequest) {
		if r.Outcome == "" {
			r.Outcome, r.Failed = model.CutTo(outcome, model.MaxFailureBytes, false), failed
			if r.Duration == 0 {
				r.Duration = time.Since(r.started)
			}
		}
	})
}

// Answered ends the request now, its answer read, for a type that tells how
// it ended only once it has asked more: chrony names a source in the
// outcome of its SOURCE_DATA after asking for the name, and that request
// is not part of the first's time.
func (a TracedAt) Answered() {
	a.edit(func(r *TracedRequest) {
		if r.Outcome == "" && r.Duration == 0 {
			r.Duration = time.Since(r.started)
		}
	})
}

// Traced says whether the request is recorded: false when the trip records
// none.
func (a TracedAt) Traced() bool { return a.t != nil }
