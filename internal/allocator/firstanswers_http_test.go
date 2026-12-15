//go:build !select_request_types || request_type_http

package allocator

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// heldSD is an http_sd endpoint whose answer, of one target, waits until
// release is closed, and the probe jobs of a job that discovers with it,
// asked every 5m within 2m.
func heldSD(t *testing.T) (release chan struct{}, probes string) {
	t.Helper()
	release = make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = fmt.Fprint(w, `[{"targets": ["db1.example:8443"]}]`)
	}))
	t.Cleanup(server.Close)
	return release, fmt.Sprintf(`probe_jobs:
  - name: websites
    collector: demo
    target_template: https://{{address}}/health
    targets: [https://web.example/health]
    discovery:
      - name: cmdb
        http_sd:
          url: %s/sd
          refresh_interval: 5m
          timeout: 2m
`, server.URL)
}

// A restarted allocator keeps nothing of what its sources found, so its
// first member list waits for each source's first answer: formed before it,
// the bundles and service discovery answers would lack the source's
// targets until it answered, and every replica would drop them and take
// them again. Once the source answers, the list forms at once, past the
// settle time, with the source's targets.
func TestTheFirstMemberListWaitsForTheDiscoverySources(t *testing.T) {
	release, probes := heldSD(t)
	clock := newFakeClock()
	a := New(mustLoad(t, writeInputs(t, testConfig, "", probes)), Options{Settle: 15 * time.Second, Clock: clock, Logger: testutil.QuietLogger(t)})
	t.Cleanup(a.BeginShutdown)
	a.StartDiscovery()
	beat(t, a, "r1")
	keepBeating(t, a, clock, time.Minute, "r1")
	if got := effective(a); got != nil {
		t.Fatalf("the member list formed as %v before the source answered", got)
	}
	close(release)
	testutil.WaitFor(t, "the member list to form once the source answered", func() bool { return effective(a) != nil })
	if groups, err := a.SD("websites"); err != nil || len(groups) != 2 {
		t.Errorf("the job's targets %+v, %v: want the one it writes and the one discovered", groups, err)
	}
}

// The wait is bounded: a source that neither answers nor fails within its
// timeout does not keep the member list from forming past it.
func TestTheFirstMemberListWaitsNoLongerThanTheSourcesTimeout(t *testing.T) {
	_, probes := heldSD(t)
	clock := newFakeClock()
	logs := &syncBuffer{}
	a := New(mustLoad(t, writeInputs(t, testConfig, "", probes)), Options{Settle: 15 * time.Second, Clock: clock, Logger: slog.New(slog.NewTextHandler(logs, nil))})
	t.Cleanup(a.BeginShutdown)
	a.StartDiscovery()
	beat(t, a, "r1")
	keepBeating(t, a, clock, 110*time.Second, "r1")
	if got := effective(a); got != nil {
		t.Fatalf("the member list formed as %v within the source's timeout", got)
	}
	keepBeating(t, a, clock, 20*time.Second, "r1")
	if got := effective(a); len(got) != 1 {
		t.Fatalf("the member list is %v past the source's timeout", got)
	}
	if !strings.Contains(logs.String(), "member list formed before every discovery source answered") {
		t.Errorf("not logged:\n%s", logs.String())
	}
}
