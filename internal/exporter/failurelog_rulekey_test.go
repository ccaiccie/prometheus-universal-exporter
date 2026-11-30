package exporter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// remembers reports whether a failure is remembered under key: what a scrape
// asked of the key of each of its rules while it made those keys, kept for
// the oracles that log the rules as they were logged then.
func (f *failureLog) remembers(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.entries[key] != nil
}

// staticTargetWas began the target of the key of a static target's own
// failures, before its name, while a key was read to tell whose it was.
const staticTargetWas = "static target "

// tripKeyOf is the key of the trip a table of the tests names by a
// collector, a target and a file: of the static target whose name follows
// staticTargetWas in target, when no file is named, and else of what a trip
// found at target.
func tripKeyOf(collector, target, file string) subjectKey {
	if name, static := strings.CutPrefix(target, staticTargetWas); static && file == "" {
		return staticTargetKey(collector, name)
	}
	return failureKey(collector, target, file)
}

// ruleFailureKeyJoined is the bytes of ruleFailureKey, of its parts joined
// in one expression: the bytes of the trip's key, the marker, the name and
// the expression each after its length and a NUL, and the items. It is the
// oracle of TestARulesKeyIsItsPartsJoinedHoweverItIsMade and of the tests
// that look for a rule's entry without asking the log for its key.
func ruleFailureKeyJoined(key, metric, expression, items string) string {
	return key + "\x00rule\x00" + strconv.Itoa(len(metric)) + "\x00" + metric + strconv.Itoa(len(expression)) + "\x00" + expression + items
}

// A rule's key is, byte for byte, the bytes of its trip's key, the marker,
// its name and its expression each after its length and a NUL, and its
// items, as they are when joined in one expression: the key the failure log
// makes when it first remembers the rule's failure, which it returns; and so
// are the bytes a lookup writes in place of a key: after whatever its buffer
// held, and with nothing left of a longer key written there before. The log
// makes the key in one allocation, of the bytes it wrote to look for the
// rule, where the scrape made it in two, the room of its size and the
// string: remembering a failure allocates the entry and the key, at every
// length, and less than two keys' bytes; under
// the race detector, which changes what is allocated, they are not counted. It is so over 30,000 generated rules
// whose trip, name, expression and items hold NULs, the marker of a rule's
// key and digits, with names and expressions of every length at which the
// count of the length's digits changes, up to 12,000 bytes.
//
// Two rules whose names hold a NUL, which a key of the parts joined by NULs
// would not tell apart — the name "a\x003\x00xyz" without an expression or
// items, and the name "a" with the expression "xyz" and the items
// "0\x00\x00" — have two keys, as every two of the generated rules that
// differ have.
func TestARulesKeyIsItsPartsJoinedHoweverItIsMade(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 30))
	pieces := []string{".a", ".b", " #", "\x00", "\x00rule\x00", "rule", "0", "1", "12\x00", "é", ""}
	part := func() string {
		var b strings.Builder
		for range random.IntN(5) {
			b.WriteString(pieces[random.IntN(len(pieces))])
		}
		return b.String()
	}
	trip := failureKey("web", "http://a", "").bytes
	if a, b := ruleFailureKey(trip, "a\x003\x00xyz", "", ""), ruleFailureKey(trip, "a", "xyz", "0\x00\x00"); a == b {
		t.Errorf("two rules whose names differ have the one key %q", a)
	}
	lengths := []int{0, 1, 9, 10, 11, 99, 100, 101, 999, 1000, 1001, 9999, 10000, 12000}
	type rule struct{ trip, metric, expression, items string }
	var buffer []byte
	// remembered is a failure log that remembers the failure of one rule
	// at a time: under is the key it made of the rule.
	remembered, quiet := newFailureLog(), slog.New(slog.DiscardHandler)
	underOf := func(trip, metric, expression, items string) string {
		under := remembered.ruleFailedFor(context.Background(), configRead{}, quiet, slog.LevelWarn, subjectKey{bytes: trip}, metric, expression, items, "failed", "metric", nil)
		remembered.forget(subjectKey{bytes: under})
		return under
	}
	distinct, long := map[string]bool{}, 0
	// rules are the rules by the key each has.
	rules, plain := map[string]rule{}, 0
	// twin is a rule whose name, read with NULs between the parts, would
	// be the parts of the one before it.
	var twin rule
	for i := range alloctest.UnlessRaced(30000, 6000) {
		trip := failureKey(part(), part(), part()).bytes
		if i%3 == 0 {
			// Rules of one trip, which differ only in what tells a rule
			// apart.
			trip = failureKey("web", "http://a", "").bytes
		}
		metric, expression, items := part(), part(), part()
		switch i % 20 {
		case 0:
			// An expression of a length whose digits are one more or one
			// fewer than its neighbour's.
			expression = strings.Repeat("x", lengths[random.IntN(len(lengths))])
			long++
		case 1:
			// And a name of such a length.
			metric = strings.Repeat("m", lengths[random.IntN(len(lengths))])
			long++
		case 2:
			// A rule without an expression whose name reads as another
			// rule's name, the length of its expression and the
			// expression, and then that other rule.
			twin = rule{trip, metric, expression, "0\x00\x00" + items}
			metric, expression = metric+"\x00"+strconv.Itoa(len(expression))+"\x00"+expression, ""
		case 3:
			trip, metric, expression, items = twin.trip, twin.metric, twin.expression, twin.items
		}
		want := ruleFailureKeyJoined(trip, metric, expression, items)
		made := rule{trip, metric, expression, items}
		if other, seen := rules[want]; seen && other != made {
			t.Fatalf("the rules %q and %q have the one key %q", other, made, want)
		}
		rules[want] = made
		if !strings.Contains(metric, "\x00") {
			plain++
		}
		if got := underOf(trip, metric, expression, items); got != want {
			t.Fatalf("the key of the rule %q, %q, %q of %q is\n%q\nwant its parts joined\n%q", metric, expression, items, trip, got, want)
		}
		if got := ruleFailureKey(trip, metric, expression, items); got != want {
			t.Fatalf("the key the tests name the rule %q, %q, %q of %q by is\n%q\nwant its parts joined\n%q", metric, expression, items, trip, got, want)
		}
		buffer = appendRuleFailureKey(buffer[:0], trip, metric, expression, items)
		if string(buffer) != want {
			t.Fatalf("the bytes a lookup of the rule %q, %q, %q of %q writes are\n%q\nwant its key\n%q", metric, expression, items, trip, buffer, want)
		}
		if after := appendRuleFailureKey([]byte("kept"), trip, metric, expression, items); string(after) != "kept"+want {
			t.Fatalf("written after other bytes, the key of the rule %q, %q, %q of %q is\n%q\nwant them and then\n%q", metric, expression, items, trip, after, want)
		}
		distinct[want] = true
	}
	if len(distinct) < 4000 || long < 500 || plain < 2000 {
		t.Errorf("%d keys that differ and %d of long names and expressions were compared, and %d have names without a NUL: the generator shows too little", len(distinct), long, plain)
	}
	if alloctest.RaceDetector {
		// The race detector changes what is allocated.
		return
	}
	// A key is made once, a string of the bytes written to look for the
	// rule, whatever the digits of its lengths: with the entry it is the
	// two allocations of a failure remembered, and its bytes are there
	// once.
	var kept string
	longest := lengths[len(lengths)-1]
	for _, length := range lengths {
		name, expression := strings.Repeat("m", length), strings.Repeat("x", longest-length)
		remember := func() { kept = underOf(trip, name, expression, ".items[]") }
		if allocs := alloctest.AllocsAtMost(20, 2, remember); allocs > 2 {
			t.Errorf("the failure of a rule with a name of %d bytes and an expression of %d is remembered in %v allocations, want 2: the entry and the key", len(name), len(expression), allocs)
		}
		if size := alloctest.BytesAtMost(20, uint64(2*longest), remember); size > uint64(2*longest) || len(kept) < longest {
			t.Errorf("the failure of a rule with a name of %d bytes and an expression of %d is remembered in %d bytes under a key of %d, want less than two keys of %d and more", len(name), len(expression), size, len(kept), longest)
		}
	}
}

// Rules are looked up from many scrapes at once, of one trip and of others,
// with keys of a few bytes and of thousands, while failures are remembered
// and forgotten: each lookup finds the rule under its own key or not at all,
// never under the bytes another lookup wrote, which the race detector also
// holds the one buffer to.
func TestRulesAreLookedUpFromManyScrapesAtOnce(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	f := newFailureLog()
	failed := errors.New("value is missing")
	var scrapes sync.WaitGroup
	var wrong atomic.Pointer[string]
	var hits atomic.Int64
	for scrape := range 6 {
		scrapes.Go(func() {
			trip := failureKey("web", fmt.Sprintf("http://t%d", scrape%2), "")
			for round := range alloctest.UnlessRaced(3000, 600) {
				rule := (scrape + round) % 5
				expression := fmt.Sprintf(".e%d | %s", rule, strings.Repeat("x", []int{0, 40, 4000}[rule%3]))
				want := ruleFailureKeyJoined(trip.bytes, "m", expression, "")
				got, remembered := f.rememberedRule(trip, "m", expression, "")
				if remembered && got != want {
					said := fmt.Sprintf("the rule %d of %q was found under a key of %d bytes, want its own of %d", rule, trip.bytes, len(got), len(want))
					wrong.Store(&said)
					return
				}
				if remembered {
					hits.Add(1)
				}
				switch round % 3 {
				case 0:
					if under := f.ruleFailedFor(context.Background(), configRead{}, logger, slog.LevelWarn, trip, "m", expression, "", "failed", "metric", failed); under != want {
						said := fmt.Sprintf("the failure of the rule %d of %q is remembered under a key of %d bytes, want its own of %d", rule, trip.bytes, len(under), len(want))
						wrong.Store(&said)
						return
					}
				case 1:
					f.remembersRules(trip, map[string]bool{want: true})
				default:
					f.recovered(logger, trip.rule(want), "recovered")
				}
			}
		})
	}
	scrapes.Wait()
	if said := wrong.Load(); said != nil {
		t.Fatal(*said)
	}
	if hits.Load() == 0 {
		t.Error("no lookup found its rule remembered")
	}
}
