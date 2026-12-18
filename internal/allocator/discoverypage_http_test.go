//go:build !select_request_types || request_type_http

package allocator

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// The status lists what the inputs in force left out of what the sources
// found, and the page names a failing source at its top, which keeps what
// it last found.
func TestTheStatusPageShowsWhatDiscoveryLeftOutAndWhatFails(t *testing.T) {
	p := writeInputs(t, testConfig, "", discoveredProbes)
	sd := testutil.WriteIn(t, filepath.Dir(p.ProbeTargets), "sd/a.json", discoveredGroups)
	a, _ := settledAllocator(t, mustLoad(t, p), "r1")
	a.refreshDiscovery(context.Background())
	left := a.Status().LeftOut
	if len(left) != 1 || !strings.Contains(left[0], `"https://bad host:1/health"`) || !strings.HasPrefix(left[0], `probe job "websites"`) {
		t.Fatalf("left out %q", left)
	}
	statusPage := func() string {
		rec := httptest.NewRecorder()
		a.serveStatusPage(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("answered %d", rec.Code)
		}
		return rec.Body.String()
	}
	page := statusPage()
	if !strings.Contains(page, `<p id="left-out">Left out of the targets in force, 1:</p>`) || strings.Contains(page, `id="sources-failing"`) {
		t.Errorf("before a failure, the page is:\n%s", page)
	}
	if err := os.WriteFile(sd, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.refreshDiscovery(context.Background())
	if page := statusPage(); !strings.Contains(page, `<p class="notice" id="sources-failing"><span class="bad">Discovery is failing:</span> <strong>cmdb</strong>. A failing source keeps what it last found. See the <a href="#sources">discovery sources</a>.</p>`) ||
		!strings.Contains(page, `<p id="left-out">`) {
		t.Errorf("with a failing source, the page is:\n%s", page)
	}
}

// A source's error is shown with what reads as a credential masked, as the
// exporter shows it.
func TestASourcesErrorIsMasked(t *testing.T) {
	p := writeInputs(t, testConfig, "", discoveredProbes)
	testutil.WriteIn(t, filepath.Dir(p.ProbeTargets), "sd/a.json", discoveredGroups)
	a, _ := settledAllocator(t, mustLoad(t, p), "r1")
	a.dmu.Lock()
	for _, s := range a.sources {
		s.lastErr = "GET http://user:hunter2@sd.example/targets failed"
	}
	a.dmu.Unlock()
	for _, src := range a.Status().Sources {
		if src.Result != "failing" || strings.Contains(src.Error, "hunter2") {
			t.Errorf("the source is %+v", src)
		}
	}
}

// A failing source that answered before keeps its last answer, and says
// so, even when that answer found nothing; one that never answered does
// not.
func TestAFailingSourceSaysItKeepsItsLastAnswer(t *testing.T) {
	p := writeInputs(t, testConfig, "", discoveredProbes)
	sd := testutil.WriteIn(t, filepath.Dir(p.ProbeTargets), "sd/a.json", "[]")
	a, _ := settledAllocator(t, mustLoad(t, p), "r1")
	statusPage := func() string {
		rec := httptest.NewRecorder()
		a.serveStatusPage(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec.Body.String()
	}
	if err := os.WriteFile(sd, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.refreshDiscovery(context.Background())
	if page := statusPage(); !strings.Contains(page, `<span class="pill error">failing</span><br>`) || strings.Contains(page, "keeping its last answer") {
		t.Errorf("a source that never answered says it keeps an answer:\n%s", page)
	}
	if err := os.WriteFile(sd, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.refreshDiscovery(context.Background())
	if err := os.WriteFile(sd, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.refreshDiscovery(context.Background())
	if page := statusPage(); !strings.Contains(page, `<span class="pill error">failing</span>, keeping its last answer`) {
		t.Errorf("a source that answered with nothing does not say it keeps that answer:\n%s", page)
	}
}
