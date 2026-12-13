//go:build request_type_solarmanv5

package config

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// An entry of a solarman_scan source, whose targets are a logger and its
// serial number, is checked at load with a sample of that form: a
// solarmanv5 collector takes it, as it would not take a bare address.
func TestASolarmanScanEntryIsCheckedWithALoggersSample(t *testing.T) {
	f, err := LoadStaticTargets(testutil.WriteFile(t, "targets.yaml", `interval: 1m
discovered_targets:
  - name: inverters
    collector: inverter
    discovery:
      - solarman_scan:
          broadcast: 192.168.1.255
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Discovered[0].Sample.Target; got != "solarmanv5://192.0.2.1:8899/1" {
		t.Errorf("sample %q", got)
	}
	cfg, err := Load(testutil.WriteFile(t, "config.yaml", `collectors:
  - name: inverter
    request:
      type: solarmanv5
      read:
        - name: soc
          address: 588
    transform:
      type: jq
    metrics:
      - name: soc
        expression: .soc
`))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateStaticTargetsAgainst(f, cfg); err != nil {
		t.Errorf("against a solarmanv5 collector: %v", err)
	}
}
