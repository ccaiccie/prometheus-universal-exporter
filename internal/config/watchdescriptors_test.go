package config

import (
	"io/fs"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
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

// The files a collector's descriptor files lead to are asked for with the
// collector's request.type taken as the validation names it (fetch.ReadFiles),
// so that a collector not yet validated has the files it will have. A
// validated collector has the ones it had: every collector of the shipped
// configurations that load in this build — the examples, the ones under
// configs and the fixtures' — and of a table of generated ones is answered
// for by its type, looked up as the collector has it, as it was before.
func TestAValidatedCollectorLeadsToTheFilesItDid(t *testing.T) {
	old := func(c *model.Collector) ([]string, string) {
		if rt := fetch.RequestTypes[c.Request.Type]; rt != nil && rt.ReadFiles != nil {
			return rt.ReadFiles(c)
		}
		return nil, ""
	}
	same := func(where string, c *model.Collector) {
		t.Helper()
		paths, read := readFiles(c)
		if wantPaths, wantRead := old(c); !slices.Equal(paths, wantPaths) || read != wantRead {
			t.Errorf("%s: collector %q leads to %v with the mark %q; it led to %v with %q", where, c.Name, paths, read, wantPaths, wantRead)
		}
	}
	collectors := 0
	for _, root := range []string{"../../examples", "../../configs", "../../testdata"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || (filepath.Ext(path) != ".yaml" && filepath.Ext(path) != ".yml") {
				return err
			}
			// A file that is no configuration, or one of a request type this
			// build has not, does not load, and has no validated collector.
			if c, loadErr := Load(path); loadErr == nil {
				for i := range c.Collectors {
					collectors++
					same(path, &c.Collectors[i])
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if collectors == 0 && fetch.RequestTypes[fetch.RequestTypeHTTP] != nil {
		t.Fatal("no shipped configuration loaded in a build with http")
	}
	dir := t.TempDir()
	r := rand.New(rand.NewPCG(7, 8))
	generated := 0
	for range 300 {
		c := generatedConfig(r, dir)
		for i := range c.Collectors {
			generated++
			same("generated", &c.Collectors[i])
		}
	}
	if generated < 300 {
		t.Fatalf("the table held %d collectors; too few to say", generated)
	}
}
