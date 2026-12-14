package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// Each wait is from half to all of the backoff doubled at each retry, and
// at most max_backoff; with no backoff there is none.
func TestRetryWaitDoublesWithJitterUpToTheMost(t *testing.T) {
	if least := LeastRetryWaits(model.RetryConfig{Attempts: 4, Backoff: model.Duration(time.Second), MaxBackoff: model.Duration(5 * time.Second)}); least != 500*time.Millisecond+time.Second+2*time.Second+2500*time.Millisecond {
		t.Fatalf("the least of four waits is %s", least)
	}
	// Waits too long for a Duration to add up come to the longest one, not
	// to a sum wrapped past it, which the static targets' check of the
	// interval would read wrong, as no wait at all when it wraps below 0.
	if least := LeastRetryWaits(model.RetryConfig{Attempts: MaxRetryAttempts, Backoff: model.Duration(100000 * time.Hour)}); least != math.MaxInt64 {
		t.Fatalf("the least of ten huge waits is %s", least)
	}
	r := model.RetryConfig{Backoff: model.Duration(time.Second), MaxBackoff: model.Duration(5 * time.Second)}
	for n, ceiling := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second} {
		for range 50 {
			if wait := RetryWait(r, n); wait < ceiling/2 || wait > ceiling {
				t.Fatalf("retry %d waited %s, want from %s to %s", n, wait, ceiling/2, ceiling)
			}
		}
	}
	if wait := RetryWait(model.RetryConfig{Backoff: model.Duration(time.Hour)}, 80); wait <= 0 {
		t.Fatalf("the 80th doubling of an hour waited %s", wait)
	}
	if wait := RetryWait(model.RetryConfig{}, 3); wait != 0 {
		t.Fatalf("no backoff waited %s", wait)
	}
}

// A retry the time left cannot hold, its wait and an attempt as long as the
// last, is not made.
func TestNoRoomForARetryPastTheDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if reason := NoRoom(ctx, time.Second, time.Second); reason != "" {
		t.Fatalf("two seconds of a minute: %s", reason)
	}
	if reason := NoRoom(ctx, 50*time.Second, 20*time.Second); !strings.Contains(reason, "a wait of 50s and an attempt as long as the last, 20s, would not end within the") {
		t.Fatalf("seventy seconds of a minute: %q", reason)
	}
	if reason := NoRoom(context.Background(), time.Hour, time.Hour); reason != "" {
		t.Fatalf("no deadline: %s", reason)
	}
}

// connectingTrip is a trip of a type that retries its connections under
// retry, with a budget of its own, counting in counts.
func connectingTrip(retry model.RetryConfig, counts *RetryCounts) context.Context {
	return WithRetryCounts(context.WithValue(context.Background(), tripRetriesKey{}, &tripRetries{retry: retry, connecting: true, budget: &retryBudget{}}), counts)
}

// refusedConnection is a dial's error for a port nothing listens on.
var refusedConnection = &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}

// A type that retries its connections retries a TCP connection that could
// not be made, each attempt within attempt_timeout, and counts the retries;
// a name that does not resolve, a target the policy refuses, a UDP socket
// and a trip without the retry are tried once. The retries of a trip's
// connections together are at most retry.attempts.
func TestRetriedDialRetriesAConnectionThatCouldNotBeMade(t *testing.T) {
	retry := model.RetryConfig{Attempts: 2, AttemptTimeout: model.Duration(time.Minute)}
	var counts RetryCounts
	ctx := connectingTrip(retry, &counts)
	tries := 0
	refusedTwice := func(ctx context.Context, _, _ string) (net.Conn, error) {
		tries++
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Minute {
			t.Errorf("attempt %d has no attempt_timeout", tries)
		}
		if tries <= 2 {
			return nil, refusedConnection
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
	conn, err := RetriedDial(refusedTwice)(ctx, "tcp", "db:5432")
	if err != nil || tries != 3 || counts.Made[RetryConnection].Load() != 2 {
		t.Fatalf("err=%v after %d tries, %d counted", err, tries, counts.Made[RetryConnection].Load())
	}
	_ = conn.Close()
	// The trip's retries are spent: its next connection is tried once.
	tries = 0
	if _, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
		tries++
		return nil, refusedConnection
	})(ctx, "tcp", "broker-2:9092"); err == nil || tries != 1 {
		t.Fatalf("a second connection of the trip: %v after %d tries", err, tries)
	}

	for name, dial := range map[string]func(ctx context.Context) error{
		"unresolved": func(ctx context.Context) error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, &net.DNSError{Err: "no such host", Name: "db", IsNotFound: true}
			})(ctx, "tcp", "db:5432")
			if err != nil && !strings.Contains(err.Error(), "not retried: the name does not resolve") {
				t.Errorf("unresolved: %v", err)
			}
			return err
		},
		"udp": func(ctx context.Context) error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, refusedConnection
			})(ctx, "udp", "ntp:123")
			return err
		},
		"refused by the policy": func(ctx context.Context) error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, &TargetRefusedError{Host: "db", Reason: "the request.denied_targets entry db"}
			})(ctx, "tcp", "db:5432")
			return err
		},
		"a certificate": func(ctx context.Context) error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority")
			})(ctx, "tcp", "db:5432")
			return err
		},
		"no retry": func(context.Context) error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, refusedConnection
			})(context.Background(), "tcp", "db:5432")
			return err
		},
	} {
		tries = 0
		if err := dial(connectingTrip(retry, &RetryCounts{})); err == nil || tries != 1 {
			t.Errorf("%s: err=%v after %d tries, want one", name, err, tries)
		}
	}
}

// A connection not made within attempt_timeout is retried, and the error of
// the last says that its attempt_timeout ended it.
func TestRetriedDialSaysTheAttemptTimeoutEndedIt(t *testing.T) {
	retry := model.RetryConfig{Attempts: 1, AttemptTimeout: model.Duration(10 * time.Millisecond)}
	tries := 0
	_, err := RetriedDial(func(ctx context.Context, _, _ string) (net.Conn, error) {
		tries++
		<-ctx.Done()
		return nil, ctx.Err()
	})(connectingTrip(retry, &RetryCounts{}), "unix", "/run/app.sock")
	if tries != 2 || err == nil || !strings.Contains(err.Error(), "the attempt ran out of its retry.attempt_timeout of 10ms") {
		t.Fatalf("%v after %d tries", err, tries)
	}
}

// A handshake the server cut short is made again with its connection; one it
// refused is not.
func TestConnectRetriedMakesAHandshakeTheServerCutShortAgain(t *testing.T) {
	retry := model.RetryConfig{Attempts: 1}
	tries := 0
	for name, c := range map[string]struct {
		failure error
		tries   int
	}{
		"reset":   {fmt.Errorf("TLS handshake with db:5432: %w", syscall.ECONNRESET), 2},
		"closed":  {fmt.Errorf("reading the greeting of db:25: %w", ErrServerClosed), 2},
		"refused": {errors.New("TLS handshake with db:5432: remote error: tls: handshake failure"), 1},
	} {
		tries = 0
		_, err := ConnectRetried(connectingTrip(retry, &RetryCounts{}), func(context.Context) (int, error) {
			tries++
			return 0, c.failure
		})
		if err == nil || tries != c.tries {
			t.Errorf("%s: %v after %d tries, want %d", name, err, tries, c.tries)
		}
	}
}

// The budget allows a collector min_per_second retries for each second of
// its window whatever its requests, and the ratio of its requests besides; past
// that it refuses, saying why, and allows more as the window moves on.
func TestTheRetryBudgetBoundsRetriesByRequests(t *testing.T) {
	var b retryBudget
	now := time.Unix(1_000_000, 0)
	limits := &model.RetryBudget{Ratio: new(0.5), MinPerSecond: new(0.1)}
	for range 4 {
		b.deposit(now)
	}
	// 0.5 × 4 requests + 0.1 × 10 seconds: 3 retries.
	for i := range 3 {
		if refused := b.take(now, limits); refused != "" {
			t.Fatalf("retry %d: %s", i, refused)
		}
	}
	if refused := b.take(now, limits); !strings.Contains(refused, "the collector's retry budget is spent: 3 retries in the last 10s, of 4 requests") {
		t.Fatalf("the 4th retry: %q", refused)
	}
	if refused := b.take(now.Add(10*time.Second), limits); refused != "" {
		t.Fatalf("a window later: %s", refused)
	}
	if refused := b.take(now, &model.RetryBudget{Ratio: new(0.0), MinPerSecond: new(0.0)}); refused == "" {
		t.Fatal("a budget of nothing allowed a retry")
	}
}

// Only attempts, backoff, max_backoff and attempt_timeout apply to a type
// that retries its connections.
func TestARetryKeyAboutAnswersIsRefusedForATypeThatRetriesConnecting(t *testing.T) {
	rt := &RequestType{Name: "tcp", RetriesConnecting: true}
	for _, key := range retryKeys {
		if err := retryKeyRefusal(rt, key); err == nil || !strings.Contains(err.Error(), "retries only a connection that could not be made") {
			t.Errorf("%s: %v", key, err)
		}
	}
	for _, key := range []string{"attempts", "backoff", "max_backoff", "attempt_timeout"} {
		if err := retryKeyRefusal(rt, key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
}

// A server that closes the connection before it greets is connected to
// again, and its greeting read on the next connection.
func TestNetDialGreetedConnectsAgainToAServerThatClosedBeforeItGreeted(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for n := 0; ; n++ {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			if n > 0 {
				_, _ = conn.Write([]byte("220 ready\r\n"))
			}
			_ = conn.Close()
		}
	}()
	var counts RetryCounts
	ctx, cancel := context.WithTimeout(connectingTrip(model.RetryConfig{Attempts: 1}, &counts), 5*time.Second)
	defer cancel()
	greeting := ""
	conn, err := NetDialGreeted(ctx, NetAddress{Host: "127.0.0.1", HostPort: ln.Addr().String()}, nil, func(conn *NetConn) error {
		line, err := NetLine(conn.Reader, 512)
		if errors.Is(err, io.EOF) {
			err = ErrServerClosed
		}
		greeting = line
		return err
	})
	if err != nil || greeting != "220 ready\r\n" || counts.Made[RetryConnection].Load() != 1 {
		t.Fatalf("%q, %v, %d retries", greeting, err, counts.Made[RetryConnection].Load())
	}
	conn.End()
}

// A retry the collector's budget refuses is not made, is counted as refused,
// and its connection's error says why.
func TestARetryTheBudgetRefusesIsNotMade(t *testing.T) {
	var counts RetryCounts
	retry := model.RetryConfig{Attempts: 2, Budget: &model.RetryBudget{Ratio: new(0.0), MinPerSecond: new(0.0)}}
	tries := 0
	_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
		tries++
		return nil, refusedConnection
	})(connectingTrip(retry, &counts), "tcp", "db:5432")
	if tries != 1 || err == nil || !strings.Contains(err.Error(), "not retried: the collector's retry budget is spent") || counts.Refused.Load() != 1 {
		t.Fatalf("%v after %d tries, %d refused", err, tries, counts.Refused.Load())
	}
	if err := CheckRetry(model.RetryConfig{Budget: &model.RetryBudget{Ratio: new(-0.1)}}); err == nil || !strings.Contains(err.Error(), "request.retry.budget.ratio must be from 0 to 10") {
		t.Fatalf("a negative ratio: %v", err)
	}
}

// A server that accepts the connection and never greets is connected to
// again once the attempt's attempt_timeout is over, and the connection made
// then is held to the trip's deadline, not the attempt's.
func TestNetDialGreetedHoldsTheGreetingToTheAttemptTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	silent := make(chan net.Conn, 1)
	t.Cleanup(func() {
		if conn := <-silent; conn != nil {
			_ = conn.Close()
		}
	})
	go func() {
		for n := 0; ; n++ {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			if n == 0 {
				silent <- conn
				continue
			}
			_, _ = conn.Write([]byte("220 ready\r\n"))
			// Past the attempt's timeout, which a loaded machine still
			// greets within.
			time.Sleep(1500 * time.Millisecond)
			_, _ = conn.Write([]byte("250 later\r\n"))
		}
	}()
	var counts RetryCounts
	ctx, cancel := context.WithTimeout(connectingTrip(model.RetryConfig{Attempts: 1, AttemptTimeout: model.Duration(time.Second)}, &counts), 10*time.Second)
	defer cancel()
	conn, err := NetDialGreeted(ctx, NetAddress{Host: "127.0.0.1", HostPort: ln.Addr().String()}, nil, func(conn *NetConn) error {
		_, err := NetLine(conn.Reader, 512)
		return err
	})
	if err != nil || counts.Made[RetryTimeout].Load() != 1 {
		t.Fatalf("%v, %d timeouts", err, counts.Made[RetryTimeout].Load())
	}
	defer conn.End()
	// Read past the attempt's 1s: the trip's deadline holds the
	// connection now.
	if line, err := NetLine(conn.Reader, 512); err != nil || line != "250 later\r\n" {
		t.Fatalf("after the greeting: %q, %v", line, err)
	}
}

// A debug run is held to the collector's budget as it stands, and spends
// none of it.
func TestADebugRunSpendsNoneOfTheRetryBudget(t *testing.T) {
	c := &model.Collector{Name: "web", RetryBudget: &retryBudget{}}
	rt := &RequestType{Name: "tcp", Fields: []string{"retry"}, RetriesConnecting: true}
	debug, _ := WithRequestTrace(context.Background())
	ctx := withTripRetries(debug, rt, c, RequestOverrides{})
	CountRequest(ctx)
	if refused := tripRetriesOf(ctx).budget.take(time.Now(), nil); refused != "" {
		t.Fatal(refused)
	}
	if b := budgetOf(c); b.requests != [retryBudgetWindow]int{} || b.retries != [retryBudgetWindow]int{} {
		t.Fatalf("the debug run spent the collector's budget: %+v", b)
	}
}

// A wait never passes the trip's deadline, even in a context without one or
// with a later one, as a connection kept for later scrapes has.
func TestNoRoomHoldsAWaitToTheTripsDeadline(t *testing.T) {
	trip := context.WithValue(context.Background(), tripRetriesKey{}, &tripRetries{until: time.Now().Add(time.Second)})
	if reason := NoRoom(trip, 2*time.Second, 0); !strings.Contains(reason, "would not end within the") {
		t.Fatalf("a wait past the trip's second, without a deadline of its own: %q", reason)
	}
	later, cancel := context.WithTimeout(trip, time.Hour)
	defer cancel()
	if reason := NoRoom(later, 2*time.Second, 0); reason == "" {
		t.Fatal("a wait past the trip's second, with a later deadline of its own, had room")
	}
	if reason := NoRoom(later, 0, 0); reason != "" {
		t.Fatalf("no wait at all: %q", reason)
	}
}

// A wait cut short by the probe's end returns at once, says so, and counts
// no retry.
func TestARetryWaitCutShortCountsNoRetry(t *testing.T) {
	var counts RetryCounts
	ctx, cancel := context.WithCancel(connectingTrip(model.RetryConfig{Attempts: 1}, &counts))
	time.AfterFunc(10*time.Millisecond, cancel)
	began := time.Now()
	err := RetryingWait(ctx, time.Hour, "retry.backoff", 0, RetryConnection)
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "the wait before retrying was cut short") {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(began); took > 30*time.Second {
		t.Fatalf("the wait took %s", took)
	}
	if counts.Any() {
		t.Fatal("a wait cut short was counted")
	}
	if err := RetryingWait(connectingTrip(model.RetryConfig{Attempts: 1}, &counts), 0, "retry.backoff", 0, RetryTimeout); err != nil || !counts.Any() || counts.Made[RetryTimeout].Load() != 1 {
		t.Fatalf("a retry made: %v, counted %d", err, counts.Made[RetryTimeout].Load())
	}
}

// A clock that went back counts into the last second counted, which the
// window still holds, rather than into a second it has emptied.
func TestTheRetryBudgetCountsABackwardClockIntoTheLastSecond(t *testing.T) {
	var b retryBudget
	now := time.Unix(1_000_000, 0)
	limits := &model.RetryBudget{Ratio: new(1.0), MinPerSecond: new(0.0)}
	b.deposit(now)
	b.deposit(now.Add(-time.Hour))
	if refused := b.take(now.Add(-time.Hour), limits); refused != "" {
		t.Fatalf("the first of two retries: %s", refused)
	}
	if refused := b.take(now, limits); refused != "" {
		t.Fatalf("the second of two retries: %s", refused)
	}
	if refused := b.take(now, limits); refused == "" {
		t.Fatal("a third retry of two requests was allowed")
	}
	if (*retryBudget)(nil).take(now, limits) != "" || (*retryBudget)(nil).copied() != nil {
		t.Fatal("no budget refused a retry")
	}
}
