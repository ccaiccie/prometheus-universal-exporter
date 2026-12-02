package repository

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// partedPages are the pages kept in parts, a file each, as they grew too
// long to read as one: docs/<STEM>.md, which links its parts, and
// docs/<STEM>-<PART>.md.
var partedPages = []string{"docs/SPECIFICATION-EXPORTER.md", "docs/SPECIFICATION-CHART.md", "docs/REQUESTS.md", "docs/CONFIGURATION.md", "docs/DEVELOPMENT.md"}

// partPreamble is how a part opens, its title and a line linking the page it
// is a part of, ended by a rule; docText cuts it.
const partPreamble = "\n---\n\n"

// docParts are the parts of a page kept in parts, in the order the page
// links them, which is the order of their sections.
func docParts(t *testing.T, path string) []string {
	t.Helper()
	stem := strings.TrimSuffix(filepath.Base(path), ".md")
	var parts []string
	for _, m := range regexp.MustCompile(`\]\((`+regexp.QuoteMeta(stem)+`-[A-Z0-9-]+\.md)[)#]`).FindAllStringSubmatch(read(t, path), -1) {
		part := filepath.ToSlash(filepath.Join(filepath.Dir(path), m[1]))
		if !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	return parts
}

// docText is a page as one text: the page itself, then each of its parts,
// if it is kept in parts, without its preamble, in order. What a test reads
// of the exporter's specification, the chart's or REQUESTS.md it reads in
// it, wherever the part holding it is.
func docText(t *testing.T, path string) string {
	t.Helper()
	texts := []string{read(t, path)}
	for _, part := range docParts(t, path) {
		_, body, ok := strings.Cut(read(t, part), partPreamble)
		if !ok {
			t.Fatalf("%s does not open as a part does, with its title and a line before a rule", part)
		}
		texts = append(texts, body)
	}
	return strings.Join(texts, "\n")
}

// A page kept in parts links every part, in the order of its sections,
// and each part opens by linking the page: a part the page does not list
// is one nobody finds, and one that does not say what it is part of reads
// as a page of its own. No part is longer than maxPartLines, which the
// three pages were well over when they were split.
// maxPartLines bounds a page of docs/, a part or not; a page that grows
// past it is split into parts, as the pages in partedPages were.
const maxPartLines = 2500

func TestAPageInPartsListsThemAll(t *testing.T) {
	for _, path := range partedPages {
		stem := strings.TrimSuffix(path, ".md")
		found, err := filepath.Glob(stem + "-*.md")
		if err != nil {
			t.Fatal(err)
		}
		parts := docParts(t, path)
		if len(parts) == 0 {
			t.Fatalf("%s links %d parts; the list of its parts has moved", path, len(parts))
		}
		if sorted := slices.Sorted(slices.Values(parts)); !slices.Equal(sorted, found) {
			t.Errorf("%s links the parts %v, but there are %v", path, parts, found)
		}
		for _, part := range append([]string{path}, parts...) {
			text := read(t, part)
			if part != path && !strings.Contains(strings.SplitN(text, partPreamble, 2)[0], "]("+filepath.Base(path)+")") {
				t.Errorf("%s does not open by linking %s, which it is a part of", part, filepath.Base(path))
			}
			if lines := strings.Count(text, "\n"); lines > maxPartLines {
				t.Errorf("%s has %d lines, over %d: split it again", part, lines, maxPartLines)
			}
		}
	}
}

// No page of docs/ is longer than maxPartLines: one that grows past it is
// split into parts, a file each, which its first page lists.
func TestNoPageIsLongerThanAPart(t *testing.T) {
	pages, err := filepath.Glob("docs/*.md")
	if err != nil || len(pages) < 10 {
		t.Fatalf("found %d pages: %v", len(pages), err)
	}
	for _, page := range pages {
		if lines := strings.Count(read(t, page), "\n"); lines > maxPartLines {
			t.Errorf("%s has %d lines, over %d: split it into parts (partedPages)", page, lines, maxPartLines)
		}
	}
}
