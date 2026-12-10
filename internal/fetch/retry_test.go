package fetch

import (
	"context"
	"errors"
	"net"
	"strings"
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

// A type that retries its connections retries a TCP connection that could
// not be made, each attempt within attempt_timeout, and counts the retries;
// a name that does not resolve, a target the policy refuses, a UDP socket
// and a trip without the retry are tried once.
func TestRetriedDialRetriesAConnectionThatCouldNotBeMade(t *testing.T) {
	retry := model.RetryConfig{Attempts: 2, AttemptTimeout: model.Duration(time.Minute)}
	var counts RetryCounts
	ctx := WithRetryCounts(context.WithValue(context.Background(), dialRetryKey{}, retry), &counts)
	tries := 0
	refusedTwice := func(ctx context.Context, _, _ string) (net.Conn, error) {
		tries++
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Minute {
			t.Errorf("attempt %d has no attempt_timeout", tries)
		}
		if tries <= 2 {
			return nil, errors.New("connect: connection refused")
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
	conn, err := RetriedDial(refusedTwice)(ctx, "tcp", "db:5432")
	if err != nil || tries != 3 || counts[RetryConnection].Load() != 2 {
		t.Fatalf("err=%v after %d tries, %d counted", err, tries, counts[RetryConnection].Load())
	}
	_ = conn.Close()

	for name, dial := range map[string]func() error{
		"unresolved": func() error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, &net.DNSError{Err: "no such host", Name: "db", IsNotFound: true}
			})(ctx, "tcp", "db:5432")
			return err
		},
		"udp": func() error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, errors.New("refused")
			})(ctx, "udp", "ntp:123")
			return err
		},
		"refused by the policy": func() error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, &TargetRefusedError{Host: "db", Reason: "the request.denied_targets entry db"}
			})(ctx, "tcp", "db:5432")
			return err
		},
		"no retry": func() error {
			_, err := RetriedDial(func(context.Context, string, string) (net.Conn, error) {
				tries++
				return nil, errors.New("refused")
			})(context.Background(), "tcp", "db:5432")
			return err
		},
	} {
		tries = 0
		if err := dial(); err == nil || tries != 1 {
			t.Errorf("%s: err=%v after %d tries, want one", name, err, tries)
		}
	}
}

// A connection not made within attempt_timeout is retried, and the error of
// the last says that its attempt_timeout ended it.
func TestRetriedDialSaysTheAttemptTimeoutEndedIt(t *testing.T) {
	retry := model.RetryConfig{Attempts: 1, AttemptTimeout: model.Duration(10 * time.Millisecond)}
	ctx := context.WithValue(context.Background(), dialRetryKey{}, retry)
	tries := 0
	_, err := RetriedDial(func(ctx context.Context, _, _ string) (net.Conn, error) {
		tries++
		<-ctx.Done()
		return nil, ctx.Err()
	})(ctx, "unix", "/run/app.sock")
	if tries != 2 || err == nil || !strings.Contains(err.Error(), "the attempt ran out of its retry.attempt_timeout of 10ms") {
		t.Fatalf("%v after %d tries", err, tries)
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
