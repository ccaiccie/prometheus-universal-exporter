package repository

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// requestTypeFiles are the request types of the tree, by name, each with the
// file whose build constraint decides whether a build has it,
// internal/requesttypes/<name>.go.
func requestTypeFiles(t *testing.T) map[string]string {
	t.Helper()
	types := map[string]string{}
	files, err := filepath.Glob("internal/requesttypes/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if name := strings.TrimSuffix(filepath.Base(file), ".go"); !strings.HasSuffix(file, "_test.go") && name != "doc" {
			types[name] = file
		}
	}
	if len(types) < 6 {
		t.Fatalf("found %d request types; the files have moved", len(types))
	}
	return types
}

// requestTypeSource is the file that registers the request type name: its
// package's file of its name, internal/fetch/<name>/<name>.go, or, for
// http, internal/fetch's own type, internal/fetch/requesttype_http.go.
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
