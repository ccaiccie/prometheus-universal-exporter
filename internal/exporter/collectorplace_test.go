package exporter

import (
	"fmt"
	"math/rand/v2"
	"strconv"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A collector is found by its name where the fingerprints of its
// configuration are kept (fingerprintGeneration.place, fingerprint.go),
// where the collectors were gone through for every probe, every scrape of a
// static target and every collector the schedule asked about. The tests
// here hold that what is found is what going through them found.

// placeTestNames are the names the generated configurations draw from; the
// last two are never a collector's.
var placeTestNames = []string{"a", "b", "c", "d", "e", "f", "g", "h", "never_configured", ""}

// placeTestConfig is a configuration of count collectors named at random,
// each with a definition of its own. With unique every name is used once at
// most, as in a loaded configuration; without, two collectors may share a
// name, which no loaded configuration has (config.Validate) and which shows
// that the first so named is the one found.
func placeTestConfig(random *rand.Rand, count int, unique bool) *model.Config {
	cfg := &model.Config{}
	names := placeTestNames[:len(placeTestNames)-2]
	order := random.Perm(len(names))
	for i := range count {
		name := names[random.IntN(len(names)/2)]
		if unique {
			name = names[order[i%len(names)]]
			if i >= len(names) {
				name += strconv.Itoa(i / len(names))
			}
		}
		c := testutil.Collector(name, "text")
		c.Metrics[0].Name = fmt.Sprintf("definition_%d_%d", i, random.IntN(1000))
		cfg.Collectors = append(cfg.Collectors, c)
	}
	return cfg
}
