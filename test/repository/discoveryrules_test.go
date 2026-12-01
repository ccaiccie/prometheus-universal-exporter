//go:build discovery_rules && (!select_request_types || request_type_http)

package repository

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/eenchev/prometheus-universal-exporter/internal/allocator"
	"github.com/eenchev/prometheus-universal-exporter/internal/config"
)

// rulesExampleConfig is a configuration of the collectors the examples of
// docs/DISCOVERY-RULES.md name.
const rulesExampleConfig = `collectors:
  - name: node_metrics
    request: {type: http}
    transform: {type: regex}
    metrics: [{name: up_value, expression: 'up (\d+)'}]
  - name: kubelet
    request: {type: http}
    transform: {type: regex}
    metrics: [{name: kubelet_value, expression: 'value (\d+)'}]
`

// rulesExamples are the YAML examples of docs/DISCOVERY-RULES.md that are a
// whole file, by the file their first line names.
func rulesExamples(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range regexp.MustCompile("(?s)```yaml\n(# (allocator static target file|probe targets file|exporter static target file)\n.*?)```").FindAllStringSubmatch(read(t, "docs/DISCOVERY-RULES.md"), -1) {
		if _, twice := out[m[2]]; twice {
			t.Fatalf("docs/DISCOVERY-RULES.md has two examples of the %s", m[2])
		}
		out[m[2]] = m[1]
	}
	if len(out) != 3 {
		t.Fatalf("docs/DISCOVERY-RULES.md has examples of %d files, want the allocator's two and the exporter's", len(out))
	}
	return out
}

// The examples of docs/DISCOVERY-RULES.md load, the allocator's with the
// allocator and the exporter's with the exporter, and each matches the
// schema a build with the rules prints.
func TestTheDiscoveryRulesExamplesLoad(t *testing.T) {
	examples := rulesExamples(t)
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	paths := allocator.Paths{
		Config:        write("config.yaml", rulesExampleConfig),
		StaticTargets: write("static.yaml", examples["allocator static target file"]),
		ProbeTargets:  write("probes.yaml", examples["probe targets file"]),
	}
	if _, err := allocator.LoadInputs(paths); err != nil {
		t.Errorf("the allocator's examples: %v", err)
	}
	f, err := config.LoadStaticTargets(write("exporter.yaml", examples["exporter static target file"]))
	if err == nil {
		conf, loadErr := config.Load(paths.Config)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		err = config.ValidateStaticTargetsAgainst(f, conf)
	}
	if err != nil {
		t.Errorf("the exporter's example: %v", err)
	}
	for file, render := range map[string]func() ([]byte, error){
		"allocator static target file": allocator.StaticTargetsSchemaJSON,
		"probe targets file":           allocator.ProbeTargetsSchemaJSON,
		"exporter static target file":  config.StaticTargetsSchemaJSON,
	} {
		var doc any
		if err := yaml.Unmarshal([]byte(examples[file]), &doc); err != nil {
			t.Fatal(err)
		}
		if errs := validateAgainstSchema(parsedSchema(t, render), normalizeYAML(doc)); len(errs) > 0 {
			t.Errorf("the %s example does not match the schema:\n%s", file, strings.Join(errs, "\n"))
		}
	}
}
