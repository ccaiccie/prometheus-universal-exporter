// Package fetchtest holds what the tests of the request types that are
// packages of their own, internal/fetch/<type>, share. Only tests import it.
package fetchtest

import (
	"context"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // G501: CRAM-MD5's digest
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// FactsOf are a request's facts by key, each value written as its kind
// is: an integer in decimal, a boolean as true or false, a floating-point
// number as strconv writes it shortest, a name as it is. A key told twice
// fails the test.
func FactsOf(t *testing.T, r fetch.TracedRequest) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, f := range r.Facts {
		if _, twice := out[f.Key]; twice {
			t.Errorf("%s is told twice in %+v", f.Key, r.Facts)
		}
		switch f.Kind {
		case fetch.TraceFactBool:
			out[f.Key] = strconv.FormatBool(f.Bool)
		case fetch.TraceFactDouble:
			out[f.Key] = strconv.FormatFloat(f.Double, 'g', -1, 64)
		case fetch.TraceFactName:
			out[f.Key] = f.Name
		default:
			out[f.Key] = strconv.FormatInt(f.Int, 10)
		}
	}
	return out
}

// RequireFacts fails unless facts are exactly want.
func RequireFacts(t *testing.T, what string, facts, want map[string]string) {
	t.Helper()
	if len(facts) != len(want) {
		t.Errorf("%s tells %v, want %v", what, facts, want)
		return
	}
	for key, value := range want {
		if facts[key] != value {
			t.Errorf("%s tells %v, want %v", what, facts, want)
			return
		}
	}
}

// PhaseNames are the names of a request's phases, joined by commas, each
// checked to end after it began, and to begin no earlier than the request.
func PhaseNames(t *testing.T, r fetch.TracedRequest) string {
	t.Helper()
	names := make([]string, 0, len(r.Phases))
	for _, phase := range r.Phases {
		if phase.End.Before(phase.Start) || phase.Start.Before(r.Start()) {
			t.Errorf("%s %s: the phase %s is from %v to %v, the request from %v", r.Method, r.URL, phase.Name, phase.Start, phase.End, r.Start())
		}
		names = append(names, phase.Name)
	}
	return strings.Join(names, ",")
}

// SpanTracedRequests is a fetch of target through c whose requests are
// recorded as an exported trip's spans need them, and the requests.
func SpanTracedRequests(t *testing.T, c *model.Collector, target string) []fetch.TracedRequest {
	t.Helper()
	ctx, trace := fetch.WithSpanTrace(context.Background())
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := fetch.FetchCollector(ctx, target, c, fetch.RequestOverrides{}, nil); err != nil {
		t.Fatal(err)
	}
	return trace.Requests()
}

// WithAccount gives a collector of a test its account.
func WithAccount(user, passwordFile string) func(*model.RequestConfig) {
	return func(r *model.RequestConfig) { r.Username, r.PasswordFile = user, passwordFile }
}

// WithLogin sets how a collector logs in, auth and xoauth2, after account
// has set its account, if it sets one.
func WithLogin(auth string, xoauth2 *model.XOAuth2Config, account func(*model.RequestConfig)) func(*model.RequestConfig) {
	return func(r *model.RequestConfig) {
		if account != nil {
			account(r)
		}
		r.Auth, r.XOAuth2 = auth, xoauth2
	}
}

// CRAMMD5 is the answer to a CRAM-MD5 challenge as a server works it out,
// apart from the code under test.
func CRAMMD5(user, password, challenge string) string {
	mac := hmac.New(md5.New, []byte(password))
	_, _ = mac.Write([]byte(challenge))
	return base64.StdEncoding.EncodeToString([]byte(user + " " + hex.EncodeToString(mac.Sum(nil))))
}
