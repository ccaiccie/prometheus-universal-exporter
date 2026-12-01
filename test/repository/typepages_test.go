package repository

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// examplesLoadedElsewhere are the collectors of the request types' pages
// that name a file the reader has, by the type and the test of this package
// that writes the file before loading them.
var examplesLoadedElsewhere = map[string][2]string{
	"queue_stats_protoset": {"grpc", "TestGRPCDocumentationExamples"},
	"queue_stats_proto":    {"grpc", "TestGRPCDocumentationExamples"},
}

// The examples of each request type's page are ones a reader can use as
// written, in a build that has the type: each collectors block, and each
// collector shown alone (a block that begins "  - name:"), loads, and each
// block of static targets loads and names collectors the page shows. A
// collector shown without a transform shows how its request is written, and
// is not loaded; neither are those of examplesLoadedElsewhere, each of which
// its page still shows, and its test still declared. The kubernetes page's
// example once had a jq program YAML could not read.
func TestEveryRequestTypePagesExamplesLoad(t *testing.T) {
	pages := 0
	elsewhere := map[string]bool{}
	for name := range fetch.RequestTypes {
		if name == "http" {
			continue
		}
		pages++
		page := "docs/" + strings.ToUpper(name) + ".md"
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			shown := &model.Config{}
			var targetBlocks []string
			for _, block := range docBlocks(t, page, "yaml") {
				switch {
				case strings.HasPrefix(block, "  - name:"):
					block = "collectors:\n" + block
				case strings.HasPrefix(block, "interval:"):
					targetBlocks = append(targetBlocks, block)
					continue
				case !strings.HasPrefix(block, "collectors:\n"):
					continue
				}
				if !strings.Contains(block, "\n    transform:") {
					continue
				}
				cfg, err := config.Load(testutil.WriteIn(t, dir, "config.yaml", block))
				if _, ok := examplesLoadedElsewhere[firstCollector(block)]; ok {
					elsewhere[firstCollector(block)] = true
					continue
				}
				if err != nil {
					t.Errorf("%s: %v\n%s", page, err, block)
					continue
				}
				shown.Collectors = append(shown.Collectors, cfg.Collectors...)
			}
			if len(shown.Collectors) == 0 {
				t.Fatalf("%s shows no collector", page)
			}
			for _, block := range targetBlocks {
				targets, err := config.LoadStaticTargets(testutil.WriteIn(t, dir, "targets.yaml", block))
				if err == nil {
					err = config.ValidateStaticTargets(targets)
				}
				if err == nil {
					err = config.ValidateStaticTargetsAgainst(targets, shown)
				}
				if err != nil {
					t.Errorf("%s: %v\n%s", page, err, block)
				}
			}
		})
	}
	for collector, where := range examplesLoadedElsewhere {
		if fetch.RequestTypes[where[0]] == nil {
			continue
		}
		if !elsewhere[collector] {
			t.Errorf("examplesLoadedElsewhere names %s, which docs/%s.md does not show", collector, strings.ToUpper(where[0]))
		}
		if !declaresTest(t, where[1]) {
			t.Errorf("examplesLoadedElsewhere leaves %s to %s, which this package does not declare", collector, where[1])
		}
	}
	if pages == 0 {
		t.Fatal("the build has no request type but http")
	}
}

// firstCollector is the name of the first collector of a collectors block.
func firstCollector(block string) string {
	_, rest, _ := strings.Cut(block, "  - name: ")
	name, _, _ := strings.Cut(rest, "\n")
	return name
}

// declaresTest reports whether a test file of this package declares the
// test function name.
func declaresTest(t *testing.T, name string) bool {
	t.Helper()
	files, err := filepath.Glob("test/repository/*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.Contains(read(t, file), "\nfunc "+name+"(t *testing.T) {\n") {
			return true
		}
	}
	return false
}
