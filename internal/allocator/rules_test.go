//go:build !discovery_rules && (!select_request_types || request_type_http)

package allocator

import (
	"strings"
	"testing"
)

// A build without the discovery rules refuses observers and the rules that
// name them, or have another key of a rule, in either file, saying which
// build tag has them.
func TestABuildWithoutTheRulesRefusesThem(t *testing.T) {
	for _, files := range [][2]string{
		{"interval: 30s\nobservers:\n  - name: a\n    file_sd: {files: [a.json]}\n", ""},
		{"", "probe_jobs:\n  - name: j\n    collector: demo\n    observers: [a]\n    match: {type: group}\n"},
		{"", "probe_jobs:\n  - name: j\n    collector: demo\n    from_annotations: {prefix: a.example/, collectors: [demo]}\n"},
		{"interval: 30s\ndiscovered_targets:\n  - name: n\n    collector: demo\n    match: {type: group}\n", ""},
	} {
		_, err := LoadInputs(writeInputs(t, testConfig, files[0], files[1]))
		if err == nil || !strings.Contains(err.Error(), "build with the discovery_rules tag") {
			t.Errorf("%v", err)
		}
	}
}
