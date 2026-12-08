//go:build !select_request_types || request_type_http

package allocator

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A reload that leaves no gcp_projects source naming a key file forgets its
// shared token source, so a file renamed or replaced is not held for the
// process's life.
func TestAReloadForgetsTheTokensOfAKeyFileNoSourceNames(t *testing.T) {
	t.Cleanup(func() { fetch.ForgetSharedGCPTokens(gcpReadOnlyScope, func(string) bool { return false }) })
	a := New(mustLoad(t, writeInputs(t, testConfig, staticTargets(1), "")), Options{Clock: newFakeClock(), Logger: testutil.QuietLogger(t)})
	t.Cleanup(a.BeginShutdown)
	kept, err := fetch.SharedGCPTokens("/keys/old.json", gcpReadOnlyScope)
	if err != nil {
		t.Fatal(err)
	}
	a.syncSources(a.currentInputs())
	again, err := fetch.SharedGCPTokens("/keys/old.json", gcpReadOnlyScope)
	if err != nil {
		t.Fatal(err)
	}
	if again == kept {
		t.Error("the token source of a key file no source names was kept past the reload")
	}
}
