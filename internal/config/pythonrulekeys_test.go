package config

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// shippedRules calls each with every rule of the shipped configurations —
// the examples, the ones under configs and the fixtures' — as it is
// written: read without being validated, which a build with only some
// request types could not do for them all. It returns how many files and
// rules there were.
func shippedRules(t *testing.T, each func(path string, x *model.Collector, rule model.MetricRule)) (files, rules int) {
	t.Helper()
	for _, root := range []string{"../../examples", "../../configs", "../../testdata"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || (filepath.Ext(path) != ".yaml" && filepath.Ext(path) != ".yml") {
				return err
			}
			var written []model.Collector
			_, _ = load(path, nil, func(c *model.Config) {
				for _, collector := range c.Collectors { //nolint:gocritic // each is copied, to keep it as it was written
					collector.Metrics = slices.Clone(collector.Metrics)
					for i := range collector.Metrics {
						collector.Metrics[i].Labels = slices.Clone(collector.Metrics[i].Labels)
					}
					written = append(written, collector)
				}
			})
			if len(written) > 0 {
				files++
			}
			for i := range written {
				x := &written[i]
				x.Transform.Type = strings.ToLower(strings.TrimSpace(x.Transform.Type))
				for _, rule := range x.Metrics {
					rules++
					each(path, x, rule)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files, rules
}
