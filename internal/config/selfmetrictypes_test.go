//go:build !select_request_types || request_type_http

package config

import (
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// web.self_metrics.groups.types names request types of the source tree. A
// type switched on must be one the build has, whose families would
// otherwise never be published, and the refusal says how to build with
// it; switched off, any type of the tree is taken. The configuration's
// collector is an http one.
func TestSelfMetricTypesSwitchedOnMustBeBuilt(t *testing.T) {
	load := func(types string) error {
		_, err := Load(testutil.WriteFile(t, "config.yaml", "web: {self_metrics: {groups: {types: "+types+"}}}\n"+testutil.MinimalConfig))
		return err
	}
	if err := load("{nope: false}"); err == nil || !strings.Contains(err.Error(), `web.self_metrics.groups.types names "nope", which is no request type`) {
		t.Errorf("no request type: %v", err)
	}
	for _, name := range fetch.KnownRequestTypes {
		built := fetch.RequestTypes[name] != nil
		if err := load("{" + name + ": false}"); err != nil {
			t.Errorf("%s switched off: %v", name, err)
		}
		err := load("{" + name + ": true}")
		switch {
		case built && err != nil:
			t.Errorf("%s, built, switched on: %v", name, err)
		case !built && (err == nil || !strings.Contains(err.Error(), `web.self_metrics.groups.types switches on the self-metrics of request type "`+name+`", which this build of the exporter does not include`)):
			t.Errorf("%s, not built, switched on: %v", name, err)
		}
	}
}
