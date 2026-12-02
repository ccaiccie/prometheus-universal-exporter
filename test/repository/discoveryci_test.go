package repository

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The build with the discovery rules tests only the packages whose tests
// link the rules (tools/ci-packages.sh discovery-rules), and of the
// repository's checks those of the rules (-run '^TestTheDiscoveryRules'),
// since every other package compiles to the same code with the tag. The
// list holds every package with a file built under the tag alone and every
// one that reads discovery.Rules, leaves out one the tag cannot change, and
// each test of the repository's files built under the tag is one the
// pattern runs.
func TestTheBuildWithTheDiscoveryRulesTestsWhatTheTagChanges(t *testing.T) {
	tags, err := exec.Command("sh", "tools/request-type-tags.sh", "", "", "", "discovery_rules").Output()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("sh", "tools/ci-packages.sh", "discovery-rules", strings.TrimSpace(string(tags))).Output()
	if err != nil {
		t.Fatalf("sh tools/ci-packages.sh discovery-rules: %v", err)
	}
	module, err := exec.Command("go", "list", "-m").Output()
	if err != nil {
		t.Fatal(err)
	}
	prefix := strings.TrimSpace(string(module)) + "/"
	listed := strings.Fields(string(out))
	tagged := regexp.MustCompile(`(?m)^//go:build .*\bdiscovery_rules\b`)
	negated := regexp.MustCompile(`!discovery_rules\b`)
	files, err := filepath.Glob("internal/*/*.go")
	if err != nil {
		t.Fatal(err)
	}
	more, _ := filepath.Glob("internal/*/*/*.go")
	want := map[string]bool{prefix + "internal/discovery/rules": true}
	for _, file := range append(files, more...) {
		text := read(t, file)
		if m := tagged.FindString(text); m != "" && !negated.MatchString(m) || strings.Contains(text, "discovery.Rules.") && !strings.HasSuffix(file, "_test.go") {
			want[prefix+filepath.ToSlash(filepath.Dir(file))] = true
		}
	}
	if len(want) < 4 {
		t.Fatalf("only %v were found to be changed by the tag; the walk has stopped finding them", want)
	}
	for pkg := range want {
		if !slices.Contains(listed, pkg) {
			t.Errorf("the build with the discovery rules does not test %s, which the tag changes", pkg)
		}
	}
	for _, pkg := range []string{"internal/transform", "internal/decode", "internal/fetch", "test/repository"} {
		if slices.Contains(listed, prefix+pkg) {
			t.Errorf("the build with the discovery rules tests %s, whose tests the tag does not change or which runs on its own", pkg)
		}
	}
	run := regexp.MustCompile(`^TestTheDiscoveryRules`)
	pattern := "-run '^TestTheDiscoveryRules' ./test/repository/"
	if !strings.Contains(read(t, ".github/workflows/ci.yml"), pattern) || !strings.Contains(read(t, "Makefile"), pattern) {
		t.Fatalf("ci.yml or the Makefile no longer runs the repository's checks of the rules as %s", pattern)
	}
	checks, err := filepath.Glob("test/repository/*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, file := range checks {
		text := read(t, file)
		if m := tagged.FindString(text); m == "" || negated.MatchString(m) {
			continue
		}
		for _, name := range regexp.MustCompile(`(?m)^func (Test\w+)\(`).FindAllStringSubmatch(text, -1) {
			found++
			if !run.MatchString(name[1]) {
				t.Errorf("%s's %s is built with the discovery rules alone, but the build with them runs only -run '^TestTheDiscoveryRules'", file, name[1])
			}
		}
	}
	if found == 0 {
		t.Error("no test of test/repository is built with the discovery rules; the pattern runs nothing")
	}
}
