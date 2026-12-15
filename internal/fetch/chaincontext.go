//go:build !select_request_types || request_type_http

package fetch

import (
	"context"
	"net/http/cookiejar"
	"net/url"
	"time"
)

// What only a chain (chain.go) puts in the context of its requests, read by
// the shared request code (chainreport.go, requesttrace.go).

// withChainTrip returns ctx for the requests of a chain whose origin is
// origin.
func withChainTrip(ctx context.Context, origin *url.URL) context.Context {
	jar, _ := cookiejar.New(nil)
	return context.WithValue(ctx, chainTripKey{}, &chainTrip{origin: origin, jar: jar})
}

// withChainStep returns ctx for the requests of a step, or of one of its
// items.
func withChainStep(ctx context.Context, state *chainStepState) context.Context {
	return context.WithValue(ctx, chainStepKey{}, state)
}

// keepSecret notes the text of a value marked secret, and of each entry of
// a list one.
func (t *chainTrip) keepSecret(value any) {
	if list, ok := value.([]any); ok {
		for _, entry := range list {
			t.keepSecret(entry)
		}
		return
	}
	text := chainText(value)
	if text == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.secrets = append(t.secrets, text)
}

// cancelLastRequest records the last request of ctx's trace, a fan-out
// item's, that ended without an answer, or has not ended, as cancelled for
// why rather than failed.
func cancelLastRequest(ctx context.Context, why string) {
	onLastRequest(ctx, func(r *TracedRequest) {
		if r.Outcome != "" && !r.Failed {
			return
		}
		if r.Duration == 0 {
			r.Duration = time.Since(r.started)
		}
		r.Outcome, r.Failed, r.Cancelled = why, false, true
	})
}

// markTripFailed records that the trip failed on the last request of ctx's
// trace that was made for step, and for its fan-out item, from 1, when
// item is not 0.
func markTripFailed(ctx context.Context, step string, item int) {
	t, ok := ctx.Value(RequestTraceKey{}).(*RequestTrace)
	if !ok {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.requests) - 1; i >= 0; i-- {
		if r := &t.requests[i]; r.Step == step && (item == 0 || r.Item == item) {
			r.TripFailed = true
			return
		}
	}
}
