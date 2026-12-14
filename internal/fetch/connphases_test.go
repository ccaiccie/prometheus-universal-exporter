package fetch_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch/fetchtest"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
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

// A connection NetDial makes is timed for the request it was made for, the
// last recorded, its TLS handshake with it; NetDialFor's for the next
// request recorded; and a TLS handshake Secure makes later, as STARTTLS's,
// for the last request recorded.
func TestANetConnectionIsTimed(t *testing.T) {
	cert := testutil.SelfSigned(t, "127.0.0.1", "127.0.0.1")
	plain, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	secured := tls.NewListener(plain, &tls.Config{Certificates: []tls.Certificate{cert.TLS}, MinVersion: tls.VersionTLS12})
	t.Cleanup(func() { _ = secured.Close() })
	go func() {
		for {
			conn, err := secured.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = conn.(*tls.Conn).Handshake()
				_ = conn.Close()
			}()
		}
	}()
	address := fetch.NetAddress{Host: "127.0.0.1", HostPort: plain.Addr().String()}
	leaf, err := x509.ParseCertificate(cert.DER)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	cfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ctx, trace := fetch.WithRequestTrace(deadline)
	fetch.TraceRequest(ctx, "CONNECT", "x://127.0.0.1", nil, "", false)
	conn, err := fetch.NetDial(ctx, address, cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn.End()
	if got := fetchtest.PhaseNames(t, trace.Requests()[0]); got != "connection.connect,connection.tls" {
		t.Errorf("NetDial's request: %s", got)
	}

	ctx, trace = fetch.WithRequestTrace(deadline)
	conn, err = fetch.NetDialFor(ctx, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	fetch.TraceRequest(ctx, "OPTIONS", "sip://127.0.0.1", nil, "", false)
	fetch.TraceRequest(ctx, "STARTTLS", "x://127.0.0.1", nil, "", false)
	if err := conn.Secure(ctx, cfg, "127.0.0.1", address.HostPort); err != nil {
		t.Fatal(err)
	}
	conn.End()
	requests := trace.Requests()
	if got := fetchtest.PhaseNames(t, requests[0]); got != "connection.connect" {
		t.Errorf("NetDialFor's next request: %s", got)
	}
	if got := fetchtest.PhaseNames(t, requests[1]); got != "connection.tls" {
		t.Errorf("STARTTLS: %s", got)
	}
}

// A request ended already, as STARTTLS's once its reply is read, is
// lengthened to the end of a phase added to it later, its handshake, so its
// bar and span hold it.
func TestARequestEndedHoldsThePhasesAddedToIt(t *testing.T) {
	ctx, trace := fetch.WithSpanTrace(context.Background())
	fetch.TraceRequest(ctx, "STARTTLS", "smtp://x", nil, "", false)
	fetch.TraceOutcome(ctx, "220 ready")
	start := time.Now().Add(time.Millisecond)
	end := start.Add(5 * time.Millisecond)
	fetch.TraceAddPhases(ctx, []fetch.TracedPhase{{Name: "connection.tls", Start: start, End: end}})
	r := trace.Requests()[0]
	if r.Start().After(start) || r.Start().Add(r.Duration).Before(end) {
		t.Errorf("the request from %v for %v holds not its phase %v-%v", r.Start(), r.Duration, start, end)
	}
}
