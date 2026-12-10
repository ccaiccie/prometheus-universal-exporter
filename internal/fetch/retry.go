package fetch

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// What every request type that retries shares: the retry a request makes
// (RetryOf), the wait before each retry (RetryWait), the time each attempt
// has (AttemptContext), the retry that is not made because it could not end
// in time (NoRoom), and the count of the retries made (CountRetry).

// RetryOf is the retry of a request of c: its request.retry, each key a
// static target's retry sets replacing the collector's.
func RetryOf(c *model.Collector, overrides RequestOverrides) model.RetryConfig {
	return overrides.Retry.Over(c.Request.Retry)
}

// CheckRetry checks a retry block, a collector's or a static target's with
// the keys it leaves out at zero.
func CheckRetry(r model.RetryConfig) error {
	if r.Attempts < 0 || r.Attempts > MaxRetryAttempts {
		return fmt.Errorf("request.retry.attempts must be from 0 to %d", MaxRetryAttempts)
	}
	for _, d := range []struct {
		key   string
		value model.Duration
	}{{"backoff", r.Backoff}, {"max_backoff", r.MaxBackoff}, {"attempt_timeout", r.AttemptTimeout}} {
		if d.value < 0 {
			return fmt.Errorf("request.retry.%s must not be negative", d.key)
		}
	}
	return nil
}

// RetryWait is the wait before retry n of r, the first being 0: a random
// time from half to all of retry.backoff doubled n times, at most
// retry.max_backoff when that is set. The retries of many probes that failed
// together are so spread out, rather than all sent again at once to a target
// that is coming back, and each still waits at least half as long as asked.
func RetryWait(r model.RetryConfig, n int) time.Duration {
	ceiling := retryCeiling(r, n)
	if ceiling <= 0 {
		return 0
	}
	return ceiling - rand.N(ceiling/2+1) //nolint:gosec // G404: a wait's spread, no secret
}

// LeastRetryWaits is the least the waits before all of r's retries come to,
// each the half of its ceiling RetryWait never waits less than.
func LeastRetryWaits(r model.RetryConfig) time.Duration {
	var least time.Duration
	for n := range max(r.Attempts, 0) {
		ceiling := retryCeiling(r, n)
		least += ceiling - ceiling/2
	}
	return least
}

// retryCeiling is the most RetryWait waits before retry n of r: backoff
// doubled n times, at most max_backoff when that is set.
func retryCeiling(r model.RetryConfig, n int) time.Duration {
	ceiling := max(time.Duration(r.Backoff), 0)
	for i := 0; i < n && ceiling < math.MaxInt64/2; i++ {
		ceiling *= 2
	}
	if most := time.Duration(r.MaxBackoff); most > 0 {
		ceiling = min(ceiling, most)
	}
	return ceiling
}

// AttemptContext is ctx held to r's attempt_timeout, ctx itself when it sets
// none.
func AttemptContext(ctx context.Context, r model.RetryConfig) (context.Context, context.CancelFunc) {
	if r.AttemptTimeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, time.Duration(r.AttemptTimeout))
}

// attemptTimedOut is err, of an attempt whose context was attempt, saying
// that the attempt ran out of retry.attempt_timeout when that, and not the
// probe's time, ended it.
func attemptTimedOut(attempt, probe context.Context, r model.RetryConfig, err error) error {
	if attempt.Err() != nil && probe.Err() == nil {
		return fmt.Errorf("%w (the attempt ran out of its retry.attempt_timeout of %s)", err, time.Duration(r.AttemptTimeout))
	}
	return err
}

// NoRoom says why a retry is not made: a wait of wait, then an attempt as
// long as the last one, took, would not end before ctx's deadline. That
// retry would fail as the probe's time ran out, and the failure it ends
// with would say less than the last attempt's. "" when there is room.
func NoRoom(ctx context.Context, wait, took time.Duration) string {
	deadline, ok := ctx.Deadline()
	if !ok {
		return ""
	}
	left := time.Until(deadline)
	if wait+took < left {
		return ""
	}
	return fmt.Sprintf("a wait of %s and an attempt as long as the last, %s, would not end within the %s left of the probe's time",
		wait.Round(time.Millisecond), took.Round(time.Millisecond), max(left, 0).Round(time.Millisecond))
}

// RetryReason is why a retry was made, the reason label of
// http_exporter_retries_total.
type RetryReason int

// The reasons a retry is made: an answer, or a gRPC status, the collector
// retries; an attempt that ran out of time, its attempt_timeout or the
// connection's; a connection that could not be made or broke; and an
// HTTP/2 connection closed for a protocol error.
const (
	RetryStatus RetryReason = iota
	RetryTimeout
	RetryConnection
	RetryProtocol
)

// RetryReasons are the reason labels, by RetryReason.
var RetryReasons = [...]string{"status", "timeout", "connection", "protocol"}

// FailureReason is the reason of a retry after err, an attempt's failure
// with no answer: a timeout, or a connection.
func FailureReason(err error) RetryReason {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
		return RetryTimeout
	}
	return RetryConnection
}

// RetryCounts counts a trip's retries by reason.
type RetryCounts [len(RetryReasons)]atomic.Uint64

// Sum is the retries counted.
func (c *RetryCounts) Sum() uint64 {
	var sum uint64
	for i := range c {
		sum += c[i].Load()
	}
	return sum
}

type retryCountsKey struct{}

// WithRetryCounts is ctx whose retries are counted in counts.
func WithRetryCounts(ctx context.Context, counts *RetryCounts) context.Context {
	return context.WithValue(ctx, retryCountsKey{}, counts)
}

// CountRetry counts a retry made for reason in the counts of ctx
// (WithRetryCounts).
func CountRetry(ctx context.Context, reason RetryReason) {
	if counts, ok := ctx.Value(retryCountsKey{}).(*RetryCounts); ok {
		counts[reason].Add(1)
	}
}

// RetryingWait waits for the retry after an attempt that took took, n
// retries having been made, counting it for reason once the wait is over.
// It returns why the retry is not made: the probe's time would not hold it
// (NoRoom, a NotRetriedError), or the wait was cut short. wait is the wait, why where it comes
// from, for the debug report.
func RetryingWait(ctx context.Context, wait time.Duration, why string, took time.Duration, reason RetryReason) error {
	if reason := NoRoom(ctx, wait, took); reason != "" {
		traceWait(ctx, "not retried: "+reason)
		return NotRetriedError{reason}
	}
	if err := WaitRetry(ctx, wait); err != nil {
		traceWait(ctx, fmt.Sprintf("then the wait of %s, %s, was cut short: %v", wait.Round(time.Millisecond), why, err))
		return fmt.Errorf("the wait before retrying was cut short: %w", err)
	}
	traceWait(ctx, fmt.Sprintf("then waited %s, %s", wait.Round(time.Millisecond), why))
	CountRetry(ctx, reason)
	return nil
}

// NotRetriedError says why a retry was not made: NoRoom's reason.
type NotRetriedError struct{ Reason string }

func (e NotRetriedError) Error() string { return "not retried: " + e.Reason }

// dialRetryKey carries the retry of a trip whose type retries only its
// connections (RequestType.RetriesConnecting).
type dialRetryKey struct{}

// RetriedDial is dial retrying, under the retry ctx carries, a TCP or Unix
// socket connection that could not be made: refused, reset or not made in
// time. What is refused again on every attempt is not retried: a name that
// does not resolve, and a target the policy refuses. Each attempt to connect
// has the retry's attempt_timeout, and the error of one that ran out of it
// says so. A connection made is the connection, whatever happens on it
// after. UDP makes no connection, and is dialed once.
func RetriedDial(dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		r, ok := ctx.Value(dialRetryKey{}).(model.RetryConfig)
		if !ok || !strings.HasPrefix(network, "tcp") && network != "unix" {
			return dial(ctx, network, address)
		}
		for n := 0; ; n++ {
			attemptCtx, cancel := AttemptContext(ctx, r)
			began := time.Now()
			conn, err := dial(attemptCtx, network, address)
			if err != nil {
				err = attemptTimedOut(attemptCtx, ctx, r, err)
			}
			cancel()
			if err == nil || n >= r.Attempts || ctx.Err() != nil || unresolvedName(err) || errors.Is(err, ErrTargetRefused) {
				return conn, err
			}
			if waitErr := RetryingWait(ctx, RetryWait(r, n), "retry.backoff", time.Since(began), FailureReason(err)); waitErr != nil {
				return nil, fmt.Errorf("%w (%w)", err, waitErr)
			}
		}
	}
}

// unresolvedName says err is that of a name that does not resolve.
func unresolvedName(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && dnsErr.IsNotFound
}
