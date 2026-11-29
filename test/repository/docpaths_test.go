package repository

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// docPath is a path of the tree as the documentation writes one, in
// backquotes: a file or a directory under internal/, cmd/, tools/ or test/.
var docPath = regexp.MustCompile("`((?:internal|cmd|tools|test)/[A-Za-z0-9_./-]*[A-Za-z0-9_])/?`")

// Every file and directory of the tree that a page of the documentation
// names is there, so a page cannot point at a file that moved, as the
// benchmarks' index kept naming a test of internal/fetch after the grpc
// type became internal/fetch/grpc. A path with a placeholder in it, such
// as internal/fetch/<name>, stands for many and is not read, and a fuzz
// test's testdata/fuzz is made when an input fails, never committed.
func TestThePathsTheDocumentationNamesAreInTheTree(t *testing.T) {
	pages, err := filepath.Glob("docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	pages = append(pages, "README.md")
	checked := 0
	for _, page := range pages {
		for _, m := range docPath.FindAllStringSubmatch(read(t, page), -1) {
			path := m[1]
			if strings.ContainsAny(path, "<>*{}") || strings.HasSuffix(path, "/testdata/fuzz") {
				continue
			}
			checked++
			if _, err := os.Stat(path); err != nil {
				t.Errorf("%s names %s, which is not in the tree", page, path)
			}
		}
	}
	if checked < 50 {
		t.Fatalf("%d paths found in the documentation; the pattern has stopped matching", checked)
	}
}
