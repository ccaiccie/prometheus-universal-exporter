package repository

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// requestTypeFiles are the request types of the tree, by name, each with the
// file whose build constraint decides whether a build has it: its import in
// internal/requesttypes, for a type that is a package of its own,
// internal/fetch/<name>, or else its internal/fetch/requesttype_<name>.go.
// The guard of a build with none, requesttype_none.go, is no type.
func requestTypeFiles(t *testing.T) map[string]string {
	t.Helper()
	types := map[string]string{}
	for _, pattern := range []string{"internal/fetch/requesttype_*.go", "internal/requesttypes/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "requesttype_"), ".go")
			if name != "none" && name != "doc" {
				types[name] = file
			}
		}
	}
	if len(types) < 6 {
		t.Fatalf("found %d request types; the files have moved", len(types))
	}
	return types
}

// requestTypeSource is the file that registers the request type name: its
// package's file of its name, internal/fetch/<name>/<name>.go, for a type
// that is a package of its own, or else internal/fetch/requesttype_<name>.go.
func requestTypeSource(name string) string {
	if own := filepath.Join("internal", "fetch", name, name+".go"); fileExists(own) {
		return own
	}
	return filepath.Join("internal", "fetch", "requesttype_"+name+".go")
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
