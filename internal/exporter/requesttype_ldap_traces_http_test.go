//go:build !select_request_types || (request_type_ldap && request_type_http)

package exporter

import (
	"net/http"
	"strings"
	"testing"
)

// A debug run of an ldap collector shows each operation it sent in the
// run's requests, the timeline's bars: the bind, with the connection as its
// phase and its password as ***, then each search, one after another.
func TestADebugRunOfAnLDAPCollectorShowsEachOperationInItsTimeline(t *testing.T) {
	server, directory := ldapExporter(t)
	server.SetDebug(DebugFull)
	answer := postRun(t, server, map[string]any{"configured": "directory", "target": directory.Addr}, http.StatusOK)
	if !answer.OK {
		t.Fatalf("the run failed: %s", answer.Report)
	}
	if len(answer.Requests) != 3 {
		t.Fatalf("%d requests, want the bind and the two searches: %+v", len(answer.Requests), answer.Requests)
	}
	var end float64
	for i, want := range []string{"BIND", "SEARCH", "SEARCH"} {
		r := answer.Requests[i]
		if r.Method != want || r.Failed || r.Outcome == "" || r.StartMS == nil || r.DurationMS == nil {
			t.Fatalf("request %d is %+v, want a %s that succeeded, with its start and duration", i, r, want)
		}
		if *r.StartMS < end-0.001 {
			t.Errorf("%s begins at %vms, before the one before it ended at %vms", want, *r.StartMS, end)
		}
		end = *r.StartMS + *r.DurationMS
	}
	bind := answer.Requests[0]
	if len(bind.Phases) == 0 || bind.Phases[0].Name != "connection.connect" {
		t.Errorf("the bind's phases are %+v, want the connection's", bind.Phases)
	}
	if shown := strings.Join(bind.Headers, "\n"); !strings.Contains(shown, "***") || strings.Contains(shown, "s3cret") {
		t.Errorf("the bind's headers are %q, want its password as ***", shown)
	}
}

// A debug run of an ldap collector whose server cannot be reached shows the
// operation the connection was for, the bind, as failed: why, when it began
// and how long it was tried. Without it the timeline had a bar of the
// collector's method, SEARCH, with no outcome, start or duration.
func TestADebugRunOfAnLDAPCollectorThatCannotConnectShowsTheBindFailed(t *testing.T) {
	server, _ := ldapExporter(t)
	server.SetDebug(DebugFull)
	answer := postRun(t, server, map[string]any{"configured": "directory", "target": "127.0.0.1:1"}, http.StatusOK)
	if answer.OK {
		t.Fatal("the run of a port nothing listens on succeeded")
	}
	if len(answer.Requests) != 1 {
		t.Fatalf("%d requests, want the bind: %+v", len(answer.Requests), answer.Requests)
	}
	r := answer.Requests[0]
	if r.Method != "BIND" || r.URL != "ldap://127.0.0.1:1" || !r.Failed || !strings.Contains(r.Outcome, "connecting to 127.0.0.1:1") || r.StartMS == nil || r.DurationMS == nil {
		t.Errorf("the request is %+v, want the bind to ldap://127.0.0.1:1 failed connecting, with its start and duration", r)
	}
	if shown := strings.Join(r.Headers, "\n"); !strings.Contains(shown, "***") || strings.Contains(shown, "s3cret") {
		t.Errorf("the bind's headers are %q, want its password as ***", shown)
	}
}
