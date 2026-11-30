//go:build !select_request_types || request_type_http

package exporter

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
	"github.com/eenchev/prometheus-universal-exporter/internal/transform"
)

// retiredRead is how a trip reads a collector of the name that a reload
// removed since: what it tells the failure log is remembered nowhere, and
// its success is no recovery.
func retiredRead() configRead {
	followed := &atomic.Pointer[followedConfig]{}
	followed.Store(&followedConfig{generation: 2, defined: map[string]uint64{}})
	return configRead{followed: followed, generation: 1}
}

// A scrape of a trip that has a rule's failure remembered makes no rule's
// key either: what it allocates for the log does not grow with the rules'
// expressions. For thirty rules under log it allocates no more times, and
// within a few hundred bytes the same, with expressions of 20 KB as with
// expressions of 200 bytes — where it made a key of the expression's size
// for each of the thirty — when one rule fails on every scrape, as that of
// a target that lacks its value does for as long as it does; when every
// rule fails on every scrape; and when the scrape goes on to ask about each
// of its rules, which one of a collector a reload retired does, whose
// success is no recovery, so the failure stays remembered. A failure that
// starts and then ends has its key made once, where the two scrapes made
// sixty-one: the pair allocates less than three keys more with the long
// expressions.
//
// The bounds are those of a build without the race detector, under which
// the test is skipped: there what a scrape allocates is not the same from
// one measurement to the next.
func TestAScrapeWithARuleRememberedAllocatesNothingOfItsExpressionsSize(t *testing.T) {
	if alloctest.RaceDetector {
		t.Skip("the race detector changes what is allocated")
	}
	const short, long = 200, 20000
	type cost struct {
		allocs float64
		bytes  uint64
	}
	measure := func(length int) map[string]cost {
		c := model.Collector{Name: "generated"}
		var all []transform.RuleFailure
		for i := range 30 {
			rule := model.MetricRule{Name: fmt.Sprintf("m%d", i), Items: ".items[]", Expression: fmt.Sprintf(".values.e%d | %s", i, strings.Repeat("x", length)), ErrorMode: model.ErrorModeLog}
			c.Metrics = append(c.Metrics, rule)
			all = append(all, transform.RuleFailure{Metric: rule.Name, Expression: rule.Expression, Items: rule.Items, Failures: 1, First: model.Errorf("metric %q value is missing for item %d", rule.Name, model.Position(3)), Logged: true})
		}
		one := all[7:8]
		server, _, _ := ruleLogServer(t, testutil.Collector(c.Name, "text"))
		server.logger = slog.New(slog.DiscardHandler)
		trip := func(target string) collectLog {
			return collectLog{key: failureKey(c.Name, target, ""), attrs: []any{"collector", c.Name, "target", target, "url", target}}
		}
		ctx := context.Background()
		remembers := func(l collectLog, want int) {
			t.Helper()
			if got := server.failures.ruleFailures[l.key.bytes]; got != want {
				t.Fatalf("with expressions of %d bytes the log remembers %d failures of the rules of %q, want %d", length, got, l.key.bytes, want)
			}
		}
		costs := map[string]cost{}
		scrapes := func(what string, l collectLog, want int, scrape func()) {
			t.Helper()
			scrape()
			allocs, bytes := alloctest.Allocations(50, scrape)
			costs[what] = cost{allocs, bytes}
			remembers(l, want)
		}

		l := trip("http://one.example")
		scrapes("one rule fails on every scrape", l, 1, func() { server.logRuleFailures(ctx, configRead{}, &c, one, l, true) })
		every := trip("http://every.example")
		scrapes("every rule fails on every scrape", every, 30, func() { server.logRuleFailures(ctx, configRead{}, &c, all, every, true) })
		asked := trip("http://asked.example")
		server.logRuleFailures(ctx, configRead{}, &c, one, asked, true)
		retired := retiredRead()
		scrapes("the scrape asks about each of its rules", asked, 1, func() { server.logRuleFailures(ctx, retired, &c, nil, asked, true) })
		ends := trip("http://ends.example")
		scrapes("a failure starts and ends", ends, 0, func() {
			server.logRuleFailures(ctx, configRead{}, &c, one, ends, true)
			server.logRuleFailures(ctx, configRead{}, &c, nil, ends, true)
		})
		return costs
	}
	brief, lengthy := measure(short), measure(long)
	for _, what := range []string{"one rule fails on every scrape", "every rule fails on every scrape", "the scrape asks about each of its rules"} {
		if lengthy[what].allocs > brief[what].allocs || lengthy[what].bytes > brief[what].bytes+512 {
			t.Errorf("%s: with expressions of %d bytes the scrape allocates %v times and %d bytes for the log, and with expressions of %d bytes %v times and %d bytes; want no more, whatever the length", what, long, lengthy[what].allocs, lengthy[what].bytes, short, brief[what].allocs, brief[what].bytes)
		}
	}
	const pair = "a failure starts and ends"
	if grown := int64(lengthy[pair].bytes) - int64(brief[pair].bytes); lengthy[pair].allocs > brief[pair].allocs || grown > 3*(long-short) {
		t.Errorf("%s: with expressions of %d bytes the two scrapes allocate %v times and %d bytes for the log, and with expressions of %d bytes %v times and %d bytes: %d bytes more, want less than three keys", pair, long, lengthy[pair].allocs, lengthy[pair].bytes, short, brief[pair].allocs, brief[pair].bytes, grown)
	}
}

// fillFailureLog fills the server's failure log to its 10,000 entries with
// the failures of targets of their own, of a collector no test scrapes, and
// returns the keys they are under, for a test to make room with.
func fillFailureLog(tb testing.TB, server *Server) []subjectKey {
	tb.Helper()
	quiet := slog.New(slog.DiscardHandler)
	var filled []subjectKey
	for i := 0; len(server.failures.entries) < failureLogMaxEntries; i++ {
		key := failureKey("filling", fmt.Sprintf("http://t%d", i), "")
		server.failures.failed(quiet, slog.LevelError, key, "failed", "http", model.Errorf("connection refused"))
		filled = append(filled, key)
	}
	if len(server.failures.entries) != failureLogMaxEntries {
		tb.Fatalf("the failure log remembers %d failures, want it full at %d", len(server.failures.entries), failureLogMaxEntries)
	}
	return filled
}

// A scrape whose rules' failures the failure log does not remember makes no
// rule's key: what it allocates for the log does not grow with the rules'
// expressions. While the log is full of the failures of other targets, a
// rule that fails is logged in full on every scrape and remembered nowhere,
// for as long as the log stays full; for thirty rules under log the scrape
// allocates no more times, and within a few hundred bytes the same, with
// expressions of 20 KB as with expressions of 200 bytes — where it made a
// key of the expression's size for each rule that failed, on every scrape —
// when one rule fails and when all thirty do. So does a debug probe's
// scrape, which is remembered nowhere whether the log is full or not, and
// made a key for each failing rule that no scrape's failure was remembered
// of. The log is as full afterwards and remembers none of the rules.
//
// The bounds are those of a build without the race detector, under which
// the test is skipped: there what a scrape allocates is not the same from
// one measurement to the next.
func TestAScrapeWhoseRulesAFullLogDoesNotRememberAllocatesNothingOfItsExpressionsSize(t *testing.T) {
	if alloctest.RaceDetector {
		t.Skip("the race detector changes what is allocated")
	}
	const short, long = 200, 20000
	type cost struct {
		allocs float64
		bytes  uint64
	}
	measure := func(length int) map[string]cost {
		c := model.Collector{Name: "generated"}
		var all []transform.RuleFailure
		for i := range 30 {
			rule := model.MetricRule{Name: fmt.Sprintf("m%d", i), Items: ".items[]", Expression: fmt.Sprintf(".values.e%d | %s", i, strings.Repeat("x", length)), ErrorMode: model.ErrorModeLog}
			c.Metrics = append(c.Metrics, rule)
			all = append(all, transform.RuleFailure{Metric: rule.Name, Expression: rule.Expression, Items: rule.Items, Failures: 1, First: model.Errorf("metric %q value is missing for item %d", rule.Name, model.Position(3)), Logged: true})
		}
		one := all[7:8]
		server, _, _ := ruleLogServer(t, testutil.Collector(c.Name, "text"))
		server.logger = slog.New(slog.DiscardHandler)
		trip := func(target string) collectLog {
			return collectLog{key: failureKey(c.Name, target, ""), attrs: []any{"collector", c.Name, "target", target, "url", target}}
		}
		ctx := context.Background()
		costs := map[string]cost{}
		scrapes := func(what string, l collectLog, scrape func()) {
			t.Helper()
			scrape()
			allocs, bytes := alloctest.Allocations(50, scrape)
			costs[what] = cost{allocs, bytes}
			if got := server.failures.ruleFailures[l.key.bytes]; got != 0 {
				t.Fatalf("with expressions of %d bytes the log remembers %d failures of the rules of %q, want none", length, got, l.key.bytes)
			}
		}

		// A debug probe's scrape, of a log with room.
		probed := trip("http://probed.example")
		scrapes("a debug probe's rules fail", probed, func() {
			traced, _ := newProbeTrace(ctx)
			server.logRuleFailures(traced, configRead{}, &c, all, probed, true)
		})
		fillFailureLog(t, server)
		l := trip("http://one.example")
		scrapes("one rule fails and the log is full", l, func() { server.logRuleFailures(ctx, configRead{}, &c, one, l, true) })
		every := trip("http://every.example")
		scrapes("every rule fails and the log is full", every, func() { server.logRuleFailures(ctx, configRead{}, &c, all, every, true) })
		if len(server.failures.entries) != failureLogMaxEntries {
			t.Fatalf("with expressions of %d bytes the log remembers %d failures after the scrapes, want it full at %d", length, len(server.failures.entries), failureLogMaxEntries)
		}
		return costs
	}
	brief, lengthy := measure(short), measure(long)
	for _, what := range []string{"a debug probe's rules fail", "one rule fails and the log is full", "every rule fails and the log is full"} {
		if lengthy[what].allocs > brief[what].allocs || lengthy[what].bytes > brief[what].bytes+512 {
			t.Errorf("%s: with expressions of %d bytes the scrape allocates %v times and %d bytes for the log, and with expressions of %d bytes %v times and %d bytes; want no more, whatever the length", what, long, lengthy[what].allocs, lengthy[what].bytes, short, brief[what].allocs, brief[what].bytes)
		}
	}
}

// A rule that failed on a scrape is not logged as recovered by that scrape,
// though its failure was not remembered when the scrape reported it and is
// when the scrape looks for the rules that recovered: the log was full, and
// another scrape of the trip, at the same time, reported the rule's failure
// after room was made. The scrape holds no key of a failure that was not
// remembered, and tells such a rule by what tells a rule apart.
//
// The other scrape is made where the first is between its two failures:
// the log's clock, which a failure is reported by and which is read outside
// the log's lock, makes it, once. The first scrape's two rules both failed;
// afterwards both failures are remembered and no recovery is logged. A
// scrape of the trip on which the first rule
// works then logs its recovery, once.
func TestARuleRememberedByAnotherScrapeMeanwhileIsNotLoggedAsRecovered(t *testing.T) {
	c := model.Collector{Name: "generated"}
	var failures []transform.RuleFailure
	for i := range 2 {
		rule := model.MetricRule{Name: fmt.Sprintf("m%d", i), Expression: fmt.Sprintf(".e%d", i), ErrorMode: model.ErrorModeLog}
		c.Metrics = append(c.Metrics, rule)
		failures = append(failures, transform.RuleFailure{Metric: rule.Name, Expression: rule.Expression, Failures: 1, First: model.Errorf("metric %q value is missing", rule.Name), Logged: true})
	}
	const target = "http://a.example"
	attrs := []any{"collector", c.Name, "target", target}
	ctx := context.Background()
	type logging func(s *Server, failures []transform.RuleFailure, l collectLog, complete bool)
	// scraped makes the scrapes on a server of its own, logging as log
	// does, and returns what was logged by the two scrapes at once and by
	// the one after, and the rules' failures remembered between them.
	scraped := func(log logging, l collectLog, ruleKey func(metric, expression string) string) (atOnce, after string, remembered []bool) {
		t.Helper()
		server, logs, _ := ruleLogServer(t, testutil.Collector(c.Name, "text"))
		filled := fillFailureLog(t, server)
		clock, reports, other := server.failures.now, 0, false
		server.failures.now = func() time.Time {
			if reports++; reports == 2 && !other {
				// The first scrape has reported its first failure, which
				// the full log did not remember. Room is made, and
				// another scrape of the trip reports the same failure.
				other = true
				server.failures.forget(filled[0])
				server.failures.forget(filled[1])
				log(server, failures[:1], l, false)
			}
			return clock()
		}
		log(server, failures, l, true)
		if !other {
			t.Fatal("the other scrape was not made between the first one's failures")
		}
		atOnce = logs.String()
		logs.Reset()
		for _, f := range failures {
			remembered = append(remembered, server.failures.remembers(ruleKey(f.Metric, f.Expression)))
		}
		log(server, failures[1:], l, true)
		return atOnce, logs.String(), remembered
	}
	key := failureKey(c.Name, target, "")
	atOnce, after, remembered := scraped(func(s *Server, failures []transform.RuleFailure, l collectLog, complete bool) {
		s.logRuleFailures(ctx, configRead{}, &c, failures, l, complete)
	}, collectLog{key: key, attrs: attrs}, func(metric, expression string) string {
		return ruleFailureKeyJoined(key.bytes, metric, expression, "")
	})
	if !reflect.DeepEqual(remembered, []bool{true, true}) {
		t.Errorf("after the two scrapes at once the failures of the two rules are remembered: %v; want both", remembered)
	}
	const recovery = `"msg":"metric extraction recovered"`
	if strings.Contains(atOnce, recovery) || strings.Count(atOnce, `"level":"WARN","msg":"metric extraction failed"`) != 3 {
		t.Errorf("the two scrapes at once log\n%s\nwant the first rule's failure twice and the second's once, each in full, and no recovery", atOnce)
	}
	if strings.Count(after, recovery) != 1 || !strings.Contains(after, `"metric":"m0","stage":"metric"`) {
		t.Errorf("the scrape on which the first rule works logs\n%s\nwant its recovery, once", after)
	}
}
