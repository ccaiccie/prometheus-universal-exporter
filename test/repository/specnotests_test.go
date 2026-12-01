package repository

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The specifications hold rules, not a record of the tests each change
// added: a test says what it checks in its name and its comment, beside the
// code. § 34 keeps the rules the suite is held to, its subsections 34.1 to
// 34.34, and no section after them, nor the lists of each area's cases that
// 34.3 to 34.24 were, which restated the rules of the features' sections;
// and no specification lists a test by its name, as the sections that recorded each change's tests did, some
// nineteen thousand lines of them, nor in passing, as the chart's Helm
// tests named theirs in parentheses. A pattern of names, as
// `TestExternal*`, is a rule and stays.
func TestTheSpecificationsListNoTests(t *testing.T) {
	section := regexp.MustCompile(`^## 34\.(\d+)`)
	listed := regexp.MustCompile("`(Test|Fuzz|Benchmark)[A-Z][A-Za-z0-9_]*`")
	// The exporter's and the chart's specifications, and the Specification
	// section of each request type's page, from its heading on.
	paths, err := filepath.Glob("docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	specs := map[string]string{}
	for _, path := range paths {
		text := read(t, path)
		if strings.HasPrefix(filepath.Base(path), "SPECIFICATION-") {
			specs[path] = text
		} else if at := strings.Index(text, "\n## Specification\n"); at >= 0 {
			specs[path] = strings.Repeat("\n", strings.Count(text[:at], "\n")) + text[at:]
		}
	}
	if len(specs) < 3 {
		t.Fatalf("found the specifications %v", specs)
	}
	sections := map[string]int{}
	for _, path := range paths {
		text, ok := specs[path]
		if !ok {
			continue
		}
		// The page a part is of: docs/SPECIFICATION-EXPORTER-OTLP.md is of
		// docs/SPECIFICATION-EXPORTER.md.
		page := path
		for _, parted := range partedPages {
			if strings.HasPrefix(path, strings.TrimSuffix(parted, ".md")+"-") {
				page = parted
			}
		}
		for n, line := range strings.Split(text, "\n") {
			if m := section.FindStringSubmatch(line); m != nil {
				sections[page]++
				if number, _ := strconv.Atoi(m[1]); number > 34 || page == "docs/SPECIFICATION-EXPORTER.md" && number >= 3 && number <= 24 {
					t.Errorf("%s:%d: %q records tests; say what a test checks in its comment, and a rule in the section of its feature", path, n+1, line)
				}
			}
			if listed.MatchString(line) {
				t.Errorf("%s:%d lists a test by its name: %q", path, n+1, line)
			}
		}
	}
	for _, page := range []string{"docs/SPECIFICATION-EXPORTER.md", "docs/SPECIFICATION-CHART.md"} {
		if sections[page] == 0 {
			t.Errorf("%s has no subsection of § 34 in it or its parts; the chapter has moved", page)
		}
	}
}
