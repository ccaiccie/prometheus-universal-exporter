package repository

import (
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// examplesLoadedElsewhere are the collectors of the request types' pages
// that name a file the reader has, which the page's own test writes before
// loading them.
var examplesLoadedElsewhere = map[string]string{
	"queue_stats_protoset": "TestGRPCDocumentationExamples",
	"queue_stats_proto":    "TestGRPCDocumentationExamples",
}

// The examples of each request type's page are ones a reader can use as
// written, in a build that has the type: each collectors block, and each
// collector shown alone (a block that begins "  - name:"), loads, and each
// block of static targets loads and names collectors the page shows. A
// collector shown without a transform shows how its request is written, and
// is not loaded; neither are those of examplesLoadedElsewhere. The
// kubernetes page's example once had a jq program YAML could not read.
func TestEveryRequestTypePagesExamplesLoad(t *testing.T) {
	pages := 0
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
				if err != nil && examplesLoadedElsewhere[firstCollector(block)] != "" {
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
