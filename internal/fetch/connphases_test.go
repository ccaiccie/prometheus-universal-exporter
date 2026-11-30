package fetch_test

import (
	"context"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/fetchtest"
)

// A connection's timing of a trip that records nothing times nothing, and
// its phases are none.
func TestAConnectionOfAnUntracedTripIsNotTimed(t *testing.T) {
	ctx, timing := fetch.WithConnTiming(context.Background())
	if timing != nil || fetch.ConnTimingOf(ctx) != nil || timing.Phases() != nil {
		t.Errorf("timing %+v", timing)
	}
	if err := timing.Handshake("tls", func() error { return nil }); err != nil {
		t.Error(err)
	}
}

// The next request recorded takes the phases held for it, its span begun
// with them; one added to the last request recorded is appended to its own.
func TestHeldPhasesAreTheNextRequestsAndAddedOnesTheLasts(t *testing.T) {
	ctx, trace := fetch.WithSpanTrace(context.Background())
	began := time.Now().Add(-time.Second)
	fetch.TraceNextPhases(ctx, []fetch.TracedPhase{{Name: "connection.connect", Start: began, End: began.Add(time.Millisecond)}})
	fetch.TraceRequest(ctx, "AUTH", "redis://x", nil, "", false)
	fetch.TraceAddPhases(ctx, []fetch.TracedPhase{{Name: "connection.tls", Start: began.Add(time.Millisecond), End: began.Add(2 * time.Millisecond)}})
	fetch.TraceRequest(ctx, "INFO", "redis://x", nil, "", false)
	requests := trace.Requests()
	if got := fetchtest.PhaseNames(t, requests[0]); got != "connection.connect,connection.tls" || !requests[0].Start().Equal(began) {
		t.Errorf("the first request: %s from %v", got, requests[0].Start())
	}
	if len(requests[1].Phases) != 0 {
		t.Errorf("the second request: %+v", requests[1].Phases)
	}
}
