package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fuzzConfigSeeds are documents FuzzConfigReadersRefuseWhatTheyCannotRead
// starts from: a configuration, a static target file and a collector.
var fuzzConfigSeeds = []string{
	"collectors:\n  - name: c\n    url: http://127.0.0.1/x\n    transform: {type: jq}\n    metrics: [{name: v, expression: .v}]\n",
	"targets:\n  - name: a\n    collector: c\n    target: 127.0.0.1:80\n    params: {x: '1'}\n",
	"name: c\nurl: http://127.0.0.1/{{param_x:1}}\ntransform: {type: jq}\nmetrics: [{name: v, expression: .v}]\n",
	"&a [*a, *a, {<<: *a}]", "? [a]\n: b\n", "--- 1\n--- 2\n", "collectors: !!binary aGk=",
}

// FuzzConfigReadersRefuseWhatTheyCannotRead holds the readers of a
// configuration file, a static target file and a collector to any YAML:
// each reads it or refuses it, within five seconds, never panicking
// (go test -run=^$ -fuzz=FuzzConfigReadersRefuseWhatTheyCannotRead ./internal/config).
func FuzzConfigReadersRefuseWhatTheyCannotRead(f *testing.F) {
	for _, seed := range fuzzConfigSeeds {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, document []byte) {
		path := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(path, document, 0o600); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = Load(path, WithoutNamedFiles())
			_, _ = ParseStaticTargets(path, document)
			_, _ = ParseCollector(document, nil)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("reading %q took more than five seconds", document)
		}
	})
}
