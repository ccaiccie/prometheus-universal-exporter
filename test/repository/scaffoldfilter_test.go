//go:build !select_request_types

package repository

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The scaffold job runs under the scaffold output, not under go, so a change
// that cannot break the scaffold does not wait minutes for it. Its filter
// matches the files that can: every file of the tree that
// tools/new-request-type.sh names, every page with a list it adds a type to
// (<!-- request-types -->), and the file defining each function of
// internal/exporter that the test it writes there calls.
func TestTheScaffoldRunsWhenWhatItTouchesChanges(t *testing.T) {
	patterns, ok := ciFilters(t)["scaffold"]
	if !ok {
		t.Fatal("the changed-path filter has no scaffold output")
	}
	script := read(t, "tools/new-request-type.sh")
	need := map[string]string{}
	files := repositoryFiles(t)
	for _, file := range files {
		if strings.Contains(script, file) {
			need[file] = "tools/new-request-type.sh names it"
		}
		if strings.HasSuffix(file, ".md") && strings.Contains(read(t, file), "<!-- request-types") {
			need[file] = "it has a list of the request types the scaffold adds to"
		}
	}
	start := strings.Index(script, "package exporter\n")
	end := strings.Index(script, `>"internal/exporter/requesttype_${name}_test.go"`)
	if start < 0 || end < start {
		t.Fatal("the test tools/new-request-type.sh writes in internal/exporter was not found")
	}
	called := map[string]bool{}
	for _, m := range regexp.MustCompile(`\b([a-z][A-Za-z0-9]*)\(`).FindAllStringSubmatch(script[start:end], -1) {
		called[m[1]] = true
	}
	defined := 0
	for _, file := range files {
		if !strings.HasPrefix(file, "internal/exporter/") || strings.Contains(file[len("internal/exporter/"):], "/") || !strings.HasSuffix(file, "_test.go") {
			continue
		}
		for _, m := range regexp.MustCompile(`(?m)^func ([a-z][A-Za-z0-9]*)\(`).FindAllStringSubmatch(read(t, file), -1) {
			if called[m[1]] {
				need[file] = "it defines " + m[1] + ", which the scaffold's test calls"
				defined++
			}
		}
	}
	if defined < 3 {
		t.Errorf("only %d helpers the scaffold's test calls were found defined; the reader has stopped finding them", defined)
	}
	// What of internal/fetch the code it writes calls, and the files of the
	// tests the copy runs in internal/fetch and test/repository.
	usedOfFetch := map[string]bool{}
	for _, m := range regexp.MustCompile(`\bfetch\.([A-Z][A-Za-z0-9]*)\b`).FindAllStringSubmatch(script, -1) {
		usedOfFetch[m[1]] = true
	}
	copied := map[string]bool{}
	for pkg, names := range copyWiringTests {
		for _, name := range names {
			copied[strings.TrimPrefix(pkg, "./")+":"+name] = true
		}
	}
	found := 0
	for _, file := range files {
		dir := filepath.Dir(file) + "/"
		if dir != "internal/fetch/" && dir != "test/repository/" {
			continue
		}
		source := read(t, file)
		if dir == "internal/fetch/" && !strings.HasSuffix(file, "_test.go") {
			for name := range usedOfFetch {
				if regexp.MustCompile(`(?m)^(func|type|var|const) ` + name + `\b`).MatchString(source) {
					need[file] = "it declares fetch." + name + ", which the code the scaffold writes uses"
					found++
				}
			}
		}
		if strings.HasSuffix(file, "_test.go") {
			for _, m := range testTopLevel.FindAllStringSubmatch(source, -1) {
				if copied[dir+":"+m[1]] {
					need[file] = "it holds " + m[1] + ", which the scaffold runs in its copy"
					found++
				}
			}
		}
	}
	if found < 10 {
		t.Errorf("only %d declarations of internal/fetch the scaffold uses and tests it runs were found; the reader has stopped finding them", found)
	}
	if len(need) < 20 {
		t.Errorf("only %d files the scaffold touches were found; the reader has stopped finding them", len(need))
	}
	for file, why := range need {
		if !matchesAny(patterns, file) {
			t.Errorf("the scaffold filter does not match %s, though %s", file, why)
		}
	}
	for _, file := range []string{".github/workflows/ci.yml", ".github/ci-filters.yml", "test/repository/newrequesttype_test.go"} {
		if !matchesAny(patterns, file) {
			t.Errorf("the scaffold filter does not match %s", file)
		}
	}
	// The job's setup runs under the go output, so a change the scaffold
	// output runs the test for has to run the setup too.
	goPatterns := ciFilters(t)["go"]
	for _, file := range files {
		if matchesAny(patterns, file) && !matchesAny(goPatterns, file) {
			t.Errorf("the scaffold filter matches %s and the go filter does not, so the setup the scaffold test needs would not run", file)
		}
	}
}
