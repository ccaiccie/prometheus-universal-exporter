package config

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// The watch now reloads for the descriptor files of the configuration in
// force (Manager.descriptors). These tests hold what that left as it was: a
// configuration that names no descriptor file is watched for exactly what it
// was, in every build, the configuration the exporter starts with is read
// as Load reads it, and a manager without the watch stamps no descriptor
// file.

// The descriptor files of a configuration are the files its collectors
// name, in their order and each once, and never a certificate of the OTLP
// export or a credential file of the exporter's own authentication; a
// configuration without collectors that name one, and no configuration,
// have none.
func TestTheDescriptorFilesAreTheOnesTheCollectorsName(t *testing.T) {
	dir := t.TempDir()
	r := rand.New(rand.NewPCG(3, 4))
	for round := range 400 {
		c := generatedConfig(r, dir)
		var want []string
		for i := range c.Collectors {
			protoset, _ := ownKey(&c.Collectors[i], "protoset_file").(string)
			protos, _ := ownKey(&c.Collectors[i], "proto_files").([]string)
			for _, path := range append([]string{protoset}, protos...) {
				if path != "" && !slices.Contains(want, path) {
					want = append(want, path)
				}
			}
		}
		got := namedDescriptorFiles(c)
		if !slices.Equal(got, want) {
			t.Fatalf("round %d: the descriptor files are %v, want %v", round, got, want)
		}
		// They are among the files a refused reload is tried again for,
		// which are those the configuration named before.
		named := namedFiles(c)
		for _, path := range got {
			if !slices.Contains(named, path) {
				t.Fatalf("round %d: %s is a descriptor file and not a file the configuration names (%v)", round, path, named)
			}
		}
		withoutCollectors := *c
		withoutCollectors.Collectors = nil
		if files := namedDescriptorFiles(&withoutCollectors); len(files) != 0 {
			t.Fatalf("round %d: a configuration without collectors has the descriptor files %v", round, files)
		}
	}
	if files := namedDescriptorFiles(nil); len(files) != 0 {
		t.Fatalf("no configuration has the descriptor files %v", files)
	}
}

// LoadStamped reads the configuration the exporter starts with as Load
// does: the same configuration, or the same error, for a file that loads,
// one that is refused, one that is not YAML and one that is not there. Only
// a file that could be read leaves the descriptor files in the stamp.
func TestLoadStampedReadsWhatLoadReads(t *testing.T) {
	dir := t.TempDir()
	for name, path := range map[string]string{
		"a configuration that loads in a build with http": testutil.WriteIn(t, dir, "minimal.yaml", testutil.MinimalConfig),
		"a collector without a request type":              testutil.WriteIn(t, dir, "untyped.yaml", "collectors:\n  - name: a\n    metrics:\n      - name: v\n        expression: .v\n"),
		"no collectors":                                   testutil.WriteIn(t, dir, "empty.yaml", "collectors: []\n"),
		"not YAML":                                        testutil.WriteIn(t, dir, "broken.yaml", "collectors: [\n"),
		"no file":                                         dir + "/absent.yaml",
	} {
		want, wantErr := Load(path)
		stamp := TakeStamp(path, true)
		got, err := LoadStamped(path, &stamp)
		if (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error() {
			t.Errorf("%s: LoadStamped fails with %v, Load with %v", name, err, wantErr)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: LoadStamped reads another configuration than Load", name)
		}
		if read := name != "not YAML" && name != "no file"; (stamp.descriptors != nil) != read {
			t.Errorf("%s: the stamp has descriptor files: %v, want %v", name, stamp.descriptors != nil, read)
		}
	}
}
