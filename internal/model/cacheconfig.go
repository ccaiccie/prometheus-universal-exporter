package model

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// CacheConfig is a collector's cache.
type CacheConfig struct {
	// TTL is how long a result answers repeats of its probe.
	TTL Duration `yaml:"ttl"`
	// StaleIfError is how long after TTL a result stands in for a trip that
	// fails.
	StaleIfError Duration `yaml:"stale_if_error"`
	// Revalidate, unset or true, asks the target again with the validators
	// of an expired cached response, ETag and Last-Modified, so that an
	// unchanged response is not downloaded again (exporter/cache.go).
	Revalidate *bool `yaml:"revalidate,omitempty"`
}

var cacheConfigKeys = []string{"ttl", "stale_if_error", "revalidate"}

// UnmarshalYAML refuses unknown keys, which a custom decoder would otherwise
// accept, and explains the one-value form. The keys of a mapping merged in
// with << are checked as the cache's own keys, and an alias key is the key
// it names (KeyName). Every unknown key and wrongly typed value is reported,
// in file order (decodeBlock), as the decoder's own errors, so the rest of
// the file is read and its problems reported too.
func (c *CacheConfig) UnmarshalYAML(n *yaml.Node) error {
	n = resolveAlias(n)
	if n.Kind == yaml.ScalarNode {
		return lineError(n, "cache is a mapping: write cache: {ttl: %s} to answer repeats of a probe for %s, and add stale_if_error to answer with the last good result when the target fails", n.Value, n.Value)
	}
	if n.Kind != yaml.MappingNode {
		return lineError(n, "cache must be a mapping with ttl, stale_if_error and revalidate")
	}
	var unknown []keyProblem
	for _, entry := range MappingEntries(n) {
		if key := KeyName(entry.Key); !slices.Contains(cacheConfigKeys, key) {
			unknown = append(unknown, keyProblem{entry.Key.Line, entry.Key.Column, fmt.Sprintf("line %d: cache has the unknown key %q; it takes %s and %s", entry.Key.Line, key, strings.Join(cacheConfigKeys[:len(cacheConfigKeys)-1], ", "), cacheConfigKeys[len(cacheConfigKeys)-1])})
		}
	}
	type plain CacheConfig
	var out plain
	problems, err := decodeBlock(n, &out, unknown)
	if err != nil || len(problems) > 0 {
		return cmp.Or(err, keyProblemsError(problems))
	}
	*c = CacheConfig(out)
	return nil
}

// FailureBackoffConfig is a collector's failure_backoff: after After
// consecutive failed trips to a target, its trips fail without contacting it
// for Initial, the wait doubling with each further failure up to Max. A trip
// that failed by running out of its budget counts only when that budget was
// at least MinBudget. Each is nil until the load fills in its default
// (config.validateFailureBackoff), so a written 0 differs from an omitted
// value. Enabled false turns the backoff off, for a collector whose file's
// defaults give it one; the load then leaves FailureBackoff nil, as without
// the block, and a backoff with Enabled nil is on.
type FailureBackoffConfig struct {
	Enabled   *bool     `yaml:"enabled,omitempty"`
	After     *int      `yaml:"after"`
	Initial   *Duration `yaml:"initial"`
	Max       *Duration `yaml:"max"`
	MinBudget *Duration `yaml:"min_budget"`
}

var failureBackoffKeys = []string{"enabled", "after", "initial", "max", "min_budget"}

// BackoffSwitchedOff says whether a failure_backoff written says
// enabled: false.
func BackoffSwitchedOff(b *FailureBackoffConfig) bool {
	return b != nil && b.Enabled != nil && !*b.Enabled
}

// UnmarshalYAML refuses unknown keys in the same words as the cache's,
// naming the block, and explains the one-value form. The keys of a mapping
// merged in with << are the block's own keys, and an alias key is the key it
// names (KeyName). Every unknown key and wrongly typed value is reported in
// file order, as for the cache.
func (b *FailureBackoffConfig) UnmarshalYAML(n *yaml.Node) error {
	n = resolveAlias(n)
	if n.Kind == yaml.ScalarNode && n.ShortTag() == boolTag {
		var on bool
		if n.Decode(&on) == nil && on {
			return lineError(n, "failure_backoff is a mapping: write failure_backoff: {} to back off with the defaults of its keys")
		}
		return lineError(n, "failure_backoff is a mapping: write failure_backoff: {enabled: false} to turn off the backoff the file's defaults give the collector, or leave failure_backoff out for no backoff")
	}
	if n.Kind == yaml.ScalarNode {
		return lineError(n, "failure_backoff is a mapping: write failure_backoff: {initial: %s} to wait %s after a target's third consecutive failed scrape, and add after and max to change when it starts and how long the wait may grow", n.Value, n.Value)
	}
	if n.Kind != yaml.MappingNode {
		return lineError(n, "failure_backoff must be a mapping with enabled, after, initial, max and min_budget")
	}
	var unknown []keyProblem
	for _, entry := range MappingEntries(n) {
		if key := KeyName(entry.Key); !slices.Contains(failureBackoffKeys, key) {
			unknown = append(unknown, keyProblem{entry.Key.Line, entry.Key.Column, fmt.Sprintf("line %d: failure_backoff has the unknown key %q; it takes enabled, after, initial, max and min_budget", entry.Key.Line, key)})
		}
	}
	type plain FailureBackoffConfig
	var out plain
	problems, err := decodeBlock(n, &out, unknown)
	if err != nil || len(problems) > 0 {
		return cmp.Or(err, keyProblemsError(problems))
	}
	*b = FailureBackoffConfig(out)
	return nil
}

// Defaults of failure_backoff's keys.
const (
	DefaultFailureBackoffAfter   = 3
	DefaultFailureBackoffInitial = 30 * time.Second
	DefaultFailureBackoffMax     = 10 * time.Minute
	// DefaultFailureBackoffMinBudget is below the budget Prometheus gives a
	// scrape with its default timeout, and above what a caller asking for
	// too little time would give one.
	DefaultFailureBackoffMinBudget = time.Second
)

// CacheTTL is how long a collector's result answers repeats of its probe.
func CacheTTL(c *Collector) time.Duration { return time.Duration(c.Cache.TTL) }

// StaleIfError is how long after its TTL a collector's result stands in for a
// trip that fails.
func StaleIfError(c *Collector) time.Duration { return time.Duration(c.Cache.StaleIfError) }

// Revalidates reports whether an expired cached response of the collector is
// revalidated with a conditional request (cache.revalidate, true when unset).
func Revalidates(c *Collector) bool { return c.Cache.Revalidate == nil || *c.Cache.Revalidate }

// UsesCache reports whether the collector keeps results at all.
func UsesCache(c *Collector) bool { return CacheTTL(c) > 0 || StaleIfError(c) > 0 }
