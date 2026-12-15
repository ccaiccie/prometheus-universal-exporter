// Package fetchtest holds what the tests of the request types that are
// packages of their own, internal/fetch/<type>, share. Only tests import it.
package fetchtest

import (
	"context" //nolint:gosec // G501: CRAM-MD5's digest
	"errors"
	"strconv"
	"strings"
	"sync"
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

// memorySecrets are the secrets of the store MemorySecrets puts in force,
// by path.
var memorySecrets struct {
	once    sync.Once
	mu      sync.Mutex
	secrets map[string]string
}

// memoryBackend reads memorySecrets.
type memoryBackend struct{}

// Read is the secret at ref's path.
func (memoryBackend) Read(_ context.Context, ref fetch.SecretReference) (fetch.SecretDocument, error) {
	memorySecrets.mu.Lock()
	defer memorySecrets.mu.Unlock()
	text, ok := memorySecrets.secrets[ref.Path+ref.Version]
	if !ok {
		return fetch.SecretDocument{}, errors.New("no such secret")
	}
	return fetch.SecretDocument{Text: text}, nil
}

// MemorySecrets puts a secret store named name in force for the rest of the
// test, whose secrets are secrets, by path. Its type, fetchtest-memory, is
// registered once.
func MemorySecrets(t *testing.T, name string, secrets map[string]string) {
	t.Helper()
	memorySecrets.once.Do(func() {
		fetch.RegisterSecretStoreType(&fetch.SecretStoreType{Name: "fetchtest-memory", New: func(model.SecretStore, time.Duration) (fetch.SecretBackend, error) {
			return memoryBackend{}, nil
		}})
	})
	memorySecrets.mu.Lock()
	memorySecrets.secrets = secrets
	memorySecrets.mu.Unlock()
	entries := []model.SecretStore{{Name: name, Type: "fetchtest-memory"}}
	if err := fetch.ValidateSecretStores(entries); err != nil {
		t.Fatal(err)
	}
	fetch.FollowSecretStores(nil)
	fetch.FollowSecretStores(entries)
	t.Cleanup(func() { fetch.FollowSecretStores(nil) })
}

// Main runs a package's tests as internal/fetch's run: every TLS handshake
// and every attempt to connect to a grpc target is given half a minute, the
// bound of a hang, where the exporter gives ten and twenty seconds, which a
// test that is not about the limit would fail by on a busy machine.
func Main(m *testing.M) int {
	fetch.SetTLSHandshakeTimeout(30 * time.Second)
	fetch.SetGRPCConnectTimeout(30 * time.Second)
	return m.Run()
}

// RequireRefusalTraced fetches target through c, whose target lists refuse
// it, and requires the refusal to be the trace's last request: method of
// url, failed, not sent, its outcome the refusal, so a debug run's timeline
// and an exported trace show why nothing was sent. overrides are the
// probe's, none when left out.
func RequireRefusalTraced(t *testing.T, c *model.Collector, target, method, url string, overrides ...fetch.RequestOverrides) {
	t.Helper()
	overrides = append(overrides, fetch.RequestOverrides{})
	ctx, trace := fetch.WithRequestTrace(context.Background())
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := fetch.FetchCollector(ctx, target, c, overrides[0], nil); !errors.Is(err, fetch.ErrTargetRefused) {
		t.Fatalf("%s: %v, want it refused", target, err)
	}
	requests := trace.Requests()
	if len(requests) == 0 {
		t.Fatalf("%s: the refusal is no request of the trace", target)
	}
	r := requests[len(requests)-1]
	if r.Method != method || r.URL != url || !r.Failed || !strings.Contains(r.Outcome, "refused") {
		t.Errorf("%s: the refusal is traced as %s %s failed=%t %q, want %s %s failed", target, r.Method, r.URL, r.Failed, r.Outcome, method, url)
	}
}
