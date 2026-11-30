package repository

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// maxSourceLines bounds the lines of a Go file of the exporter's own code,
// tests, testdata and third_party aside. internal/config/config.go and
// internal/exporter/otlp.go grew past 2,600 lines each, holding loading,
// reloading and watching in one, and the queue, conversion and export of
// OTLP in the other, until they were split by concern.
const maxSourceLines = 2000

// No Go file of the code is longer than maxSourceLines: one that grows past
// it is split into files by concern, in its package.
func TestNoGoFileOfTheCodeIsTooLong(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != "." && (strings.HasPrefix(name, ".") || name == "third_party" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		text, err := os.ReadFile(path) // #nosec G304 -- a file of the repository
		if err != nil {
			return err
		}
		if lines := bytes.Count(text, []byte("\n")); lines > maxSourceLines {
			t.Errorf("%s has %d lines, over %d; split it into files by concern", filepath.ToSlash(path), lines, maxSourceLines)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
