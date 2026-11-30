//go:build !select_request_types || request_type_grpc

package config

import (
	"os"
	"testing"
)

// A target file read alone was checked, to learn which descriptor files its
// check opens (targetsChecked), against the configuration read and the one
// in force, which with no configuration read are one: it looked through
// that one's collectors twice. It now looks once, and twice only when a
// configuration was read with it, which the check opens files of too.
func TestATargetFileReadAloneLooksThroughTheConfigurationInForceOnce(t *testing.T) {
	p, _, _, _ := descriptorPair(t)
	p.write(t, p.targetsAt, messageTargets("invoices"))
	indexes, checks := countCollectorIndexes(t), countTargetChecks(t)
	p.manager.reloadMu.Lock()
	err := p.manager.apply(reloadTriggerWatch, false, true)
	p.manager.reloadMu.Unlock()
	if err != nil || messageInForce(p) != `{"queue": "invoices"}` {
		t.Fatalf("the target file read alone was not put in force: %v", err)
	}
	if got, want := indexes.Load()-checks.Load(), int64(1); got != want || checks.Load() != 1 {
		t.Errorf("the collectors were gone through %d times beside the %d checks, want %d beside 1", got, checks.Load(), want)
	}

	// Read with the configuration, both are looked through.
	p.write(t, p.targetsAt, messageTargets("orders"))
	p.write(t, p.configPath, mustRead(t, p.configPath)+"\n")
	indexes.Store(0)
	checks.Store(0)
	if err := p.manager.Reload(ReloadTriggerHTTP); err != nil {
		t.Fatal(err)
	}
	if got, want := indexes.Load()-checks.Load(), int64(2); got != want || checks.Load() != 1 {
		t.Errorf("with the configuration read too, the collectors were gone through %d times beside the %d checks, want %d beside 1", got, checks.Load(), want)
	}
}

// mustRead is the content of the file at path.
func mustRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
