package exporter

import (
	"crypto/sha256"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/tier"
)

// logSubject is one thing the failure log tells from every other, as the
// tests name it: of a kind, with the parts of that kind — a probe's
// collector, target and key; a static target's collector and name; the
// collector, address and file of what a trip found; the target and metric
// the static targets endpoint left out — and what of it failed: itself, an
// aspect of it, or a rule of it, told by its name, expression and items.
type logSubject struct {
	kind                      byte
	parts                     [3]string
	aspect                    failureAspect
	rule                      bool
	metric, expression, items string
}

// The aspects a key may end with.
var logAspects = []failureAspect{staleAspect, scheduleAspect, utf8Aspect, listingAspect, skippedAspect, carbonLinesAspect, sampleLinesAspect}

// partsOf is how many parts a subject of each kind has.
var partsOf = map[byte]int{probeSubject: 3, staticSubject: 2, addressSubject: 3, endpointSubject: 2}

// trip is the key of the subject itself, as the exporter makes it.
func (s logSubject) trip() subjectKey {
	switch s.kind {
	case probeSubject:
		return probeFailureKey(s.parts[0], s.parts[1], s.parts[2])
	case staticSubject:
		return staticTargetKey(s.parts[0], s.parts[1])
	case endpointSubject:
		return staticClashKey(s.parts[0], s.parts[1])
	}
	return failureKey(s.parts[0], s.parts[1], s.parts[2])
}

// key is the key of what of the subject failed, as the exporter makes it.
func (s logSubject) key() subjectKey {
	switch {
	case s.rule:
		trip := s.trip()
		return trip.rule(ruleFailureKey(trip.bytes, s.metric, s.expression, s.items))
	case s.aspect == "":
		return s.trip()
	case s.kind == addressSubject:
		return aspectKey(s.parts[0], s.parts[1], s.parts[2], s.aspect)
	}
	return s.trip().aspect(s.aspect)
}

// made says whether the exporter makes a key of this form: a probe's own,
// its stale answers and its rules; a static target's own, its schedule and
// its rules; a file, its rules, and the aspects of a response, a file and a
// directory; and the endpoint's.
func (s logSubject) made() bool {
	file := s.parts[2] != ""
	switch s.kind {
	case probeSubject:
		return s.rule || s.aspect == "" || s.aspect == staleAspect
	case staticSubject:
		return s.rule || s.aspect == "" || s.aspect == scheduleAspect
	case addressSubject:
		switch s.aspect {
		case "":
			return file
		case utf8Aspect, carbonLinesAspect, sampleLinesAspect:
			return !s.rule
		case listingAspect, skippedAspect:
			return !s.rule && !file
		}
		return false
	}
	return !s.rule && s.aspect == ""
}

// plain says that the subject is none of those whose key could be another's,
// or be read as another's, while a key was its parts with a NUL between
// them: none of its parts holds a NUL, its collector is named, and its
// target or address does not begin with the words a static target's own
// failures were told by.
func (s logSubject) plain() bool {
	for _, part := range []string{s.parts[0], s.parts[1], s.parts[2], s.metric, s.expression, s.items} {
		if strings.Contains(part, "\x00") {
			return false
		}
	}
	if s.kind == endpointSubject {
		return true
	}
	return s.parts[0] != "" && (s.kind == staticSubject || !strings.HasPrefix(s.parts[1], staticTargetWas))
}

// keyPartRead reads a part off the beginning of the bytes of a key: the
// digits of its length, written as a length is, a NUL, and that many bytes.
func keyPartRead(key string) (part, rest string, ok bool) {
	digits, after, found := strings.Cut(key, "\x00")
	length, err := strconv.Atoi(digits)
	if !found || err != nil || length < 0 || length > len(after) || strconv.Itoa(length) != digits {
		return "", "", false
	}
	return after[:length], after[length:], true
}

// logSubjectOf reads the subject back out of the bytes of a key and the
// encoding of its subject (appendSubjectEncoding), which the exporter never
// does: the key begins with the digest of the encoding, the encoding reads
// as the kind and parts of the subject, and what follows the digest as what
// of the subject failed. That every key reads so as the subject it was made
// of, and as no other, is what shows that no two subjects have one key, but
// for two encodings with one digest.
func logSubjectOf(encoding, key string) (logSubject, bool) {
	var s logSubject
	if encoding == "" || partsOf[encoding[0]] == 0 || len(key) < subjectDigestBytes {
		return s, false
	}
	if digest := sha256.Sum256([]byte(encoding)); key[:subjectDigestBytes] != string(digest[:]) {
		return s, false
	}
	s.kind = encoding[0]
	parts := encoding[1:]
	for i := range partsOf[s.kind] {
		var ok bool
		if s.parts[i], parts, ok = keyPartRead(parts); !ok {
			return s, false
		}
	}
	if parts != "" {
		return s, false
	}
	rest := key[subjectDigestBytes:]
	if of, rule := strings.CutPrefix(rest, ruleKeyMarker); rule {
		var named, written bool
		s.rule = true
		s.metric, of, named = keyPartRead(of)
		s.expression, s.items, written = keyPartRead(of)
		return s, named && written
	}
	if rest == "" {
		return s, true
	}
	for _, aspect := range logAspects {
		if rest == string(aspect) {
			s.aspect = aspect
			return s, true
		}
	}
	return s, false
}

// encoding is what the digest that begins the keys of the subject is taken
// of (appendSubjectEncoding).
func (s logSubject) encoding() string {
	return string(appendSubjectEncoding(nil, s.kind, s.parts[:partsOf[s.kind]]...))
}

// logSubjects makes subjects whose parts are joined of pieces that the keys
// were once read at, or could be read at: NULs, the marker of a rule's key
// and its pieces, the aspects and their names, the words a static target's
// own failures were told by, the letters of the kinds, digits as a length
// is written, and plain names. The kinds, and the aspects of each, are
// drawn as often as each other, and every so often a subject is the last
// one with one part, or what of it failed, drawn again, or the subject that
// had the last one's key (twin).
type logSubjects struct {
	random *rand.Rand
	last   logSubject
}

var logSubjectPieces = []string{
	"", "", "a", "web", "http://a", "/var/metrics", "a.prom", "m", ".a", ".items[]", " #",
	"\x00", "\x00\x00", "0", "1", "3", "12", "0\x00", "3\x00", "12\x00",
	"rule", "\x00rule", "rule\x00", "\x00rule\x00", "\x00rul", "ule\x00",
	"stale", "\x00stale", "schedule", "\x00schedule", "utf8", "\x00utf8", "listing", "\x00listing", "skipped", "\x00skipped",
	"carbon lines", "\x00carbon lines", "sample lines", "\x00sample lines", "family ",
	staticTargetWas, staticTargetWas + "a", "store", "p", "s", "e", "é",
}

func (g *logSubjects) part() string {
	var b strings.Builder
	for range g.random.IntN(4) {
		b.WriteString(logSubjectPieces[g.random.IntN(len(logSubjectPieces))])
	}
	return b.String()
}

// twin is the subject that had the key of s while a key was its parts with a
// NUL between them, for the subjects that have a simple one: what a trip
// found at an address or in a file whose name holds what was appended to the
// key of s, or stood in it.
func (s logSubject) twin() (logSubject, bool) {
	collector, target, last := s.parts[0], s.parts[1], s.parts[2]
	found := func(target, file string, aspect failureAspect) (logSubject, bool) {
		return logSubject{kind: addressSubject, parts: [3]string{collector, target, file}, aspect: aspect}, true
	}
	switch {
	case s.rule:
	case s.kind == probeSubject && s.aspect == "":
		return found(target, last+"\x00", "")
	case s.kind == probeSubject && s.aspect == staleAspect:
		return found(target+"\x00"+last+"\x00", "stale", "")
	case s.kind == staticSubject && s.aspect == scheduleAspect:
		return found(staticTargetWas+target, "schedule", "")
	case s.kind == endpointSubject && s.aspect == "":
		return logSubject{kind: addressSubject, parts: [3]string{"", staticTargetWas + collector, "family " + target}}, true
	case s.kind == addressSubject && s.aspect == utf8Aspect && last != "":
		return found(target+"\x00"+last, "", utf8Aspect)
	case s.kind == addressSubject && (s.aspect == listingAspect || s.aspect == skippedAspect) && last == "":
		return found(target, string(s.aspect), "")
	}
	return s, false
}

func (g *logSubjects) next() logSubject {
	if twin, has := g.last.twin(); has && g.random.IntN(4) == 0 {
		g.last = twin
		return twin
	}
	s := g.last
	if g.last.kind == 0 || g.random.IntN(3) == 0 {
		s = logSubject{kind: []byte{probeSubject, staticSubject, addressSubject, endpointSubject}[g.random.IntN(4)]}
		for i := range partsOf[s.kind] {
			s.parts[i] = g.part()
		}
	} else if i := g.random.IntN(4); i < partsOf[s.kind] {
		s.parts[i] = g.part()
	}
	s.aspect, s.rule, s.metric, s.expression, s.items = "", false, "", "", ""
	switch of := g.random.IntN(len(logAspects) + 4); {
	case of < len(logAspects):
		s.aspect = logAspects[of]
	case of < len(logAspects)+3:
		s.rule, s.metric, s.expression, s.items = true, g.part(), g.part(), g.part()
	}
	g.last = s
	return s
}

// No two things the failure log tells apart have one key, whatever their
// parts hold. Over 300,000 generated subjects of every kind, whose
// collectors, targets, addresses, files, static target names, probe keys,
// metric names, expressions and items are joined of NULs, the marker of a
// rule's key and its pieces, the aspects, the words a static target's
// failures were told by and lengths as a key writes them:
//
//   - each key is the digest of its subject and what of it failed, and
//     reads back, with the encoding the digest is of, as the subject the
//     key was made of (logSubjectOf), so two subjects that differ have two
//     keys, and among the generated ones no key is that of two;
//   - each key says whose it is: its collector, none for the endpoint's,
//     and the static target, by name, for a static target's own and for no
//     other;
//   - a key of what a trip found, made with its aspect at once, is the key
//     the aspect gives made after it; a key is made in one allocation, and
//     a probe that has its key makes none for its trip;
//   - thousands of the generated subjects are plain — without a NUL in any
//     part, and with a target that does not begin as a static target's own
//     failures were told — and the exporter makes keys of them.
//
// The pairs named first are the ones reported: each would have one key if
// a key were its parts with a NUL between them, and has two.
// Under the race detector it is 60,000 subjects, and the allocations, which
// the detector changes, are not counted.
func TestNoTwoSubjectsHaveOneKey(t *testing.T) {
	tier.Slow(t)
	const hex = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	for _, pair := range []struct {
		what string
		a, b logSubject
	}{
		{
			"a file named schedule in a directory named as a static target, and that target's skipped turns",
			logSubject{kind: addressSubject, parts: [3]string{"dir", staticTargetWas + "n", "schedule"}},
			logSubject{kind: staticSubject, parts: [3]string{"dir", "n"}, aspect: scheduleAspect},
		},
		{
			"a probe of a target with NULs and a rule of the probe of another target",
			logSubject{kind: probeSubject, parts: [3]string{"c", "http://t\x00\x00\x00rule\x00m\x009\x00.value #"}},
			logSubject{kind: probeSubject, parts: [3]string{"c", "http://t"}, rule: true, metric: "m", expression: ".value #\x00"},
		},
		{
			"the rules of the probes of two targets, one with NULs",
			logSubject{kind: probeSubject, parts: [3]string{"c", "t"}, rule: true, metric: "m", expression: "ab", items: "\x00\x00rule\x00m\x001\x00c\x00d"},
			logSubject{kind: probeSubject, parts: [3]string{"c", "t\x00\x00\x00rule\x00m\x002\x00ab"}, rule: true, metric: "m", expression: "c", items: "d"},
		},
		{
			"a probe answered stale and a file named stale",
			logSubject{kind: probeSubject, parts: [3]string{"c", "t"}, aspect: staleAspect},
			logSubject{kind: addressSubject, parts: [3]string{"c", "t\x00\x00", "stale"}},
		},
		{
			"a directory listed short and a file whose name is a NUL and listing",
			logSubject{kind: addressSubject, parts: [3]string{"c", "t"}, aspect: listingAspect},
			logSubject{kind: addressSubject, parts: [3]string{"c", "t", "\x00listing"}},
		},
		{
			"the bytes of a file and those of a response at an address with a NUL",
			logSubject{kind: addressSubject, parts: [3]string{"c", "t", "f"}, aspect: utf8Aspect},
			logSubject{kind: addressSubject, parts: [3]string{"c", "t\x00f"}, aspect: utf8Aspect},
		},
		{
			"a probe with a key and a file whose name is the key and a NUL",
			logSubject{kind: probeSubject, parts: [3]string{"c", "t", hex}},
			logSubject{kind: addressSubject, parts: [3]string{"c", "t", hex + "\x00"}},
		},
		{
			"the endpoint's metric of a target and a file of a directory named as the target, read by a collector without a name",
			logSubject{kind: endpointSubject, parts: [3]string{"n", "demo"}},
			logSubject{kind: addressSubject, parts: [3]string{"", staticTargetWas + "n", "family demo"}},
		},
	} {
		if !pair.a.made() || !pair.b.made() {
			t.Errorf("%s: the exporter makes no key of one of the two", pair.what)
		}
		if pair.a.key().bytes == pair.b.key().bytes {
			t.Errorf("%s: the two have the one key %q", pair.what, pair.a.key().bytes)
		}
		if pair.a.plain() && pair.b.plain() {
			t.Errorf("%s: both are taken for plain subjects", pair.what)
		}
	}

	generator := &logSubjects{random: rand.New(rand.NewPCG(29, 1))}
	keys := map[string]logSubject{}
	kinds, forms := map[byte]int{}, map[string]int{}
	var plain, nuls int
	for range alloctest.UnlessRaced(300000, 60000) {
		s := generator.next()
		key := s.key()
		if read, ok := logSubjectOf(s.encoding(), key.bytes); !ok || read != s {
			t.Fatalf("the key %q of %+v reads as %+v (a key: %v)", key.bytes, s, read, ok)
		}
		if other, seen := keys[key.bytes]; seen && other != s {
			t.Fatalf("%+v and %+v have the one key %q", other, s, key.bytes)
		}
		keys[key.bytes] = s
		whose := subjectKey{bytes: key.bytes, collector: s.parts[0]}
		switch s.kind {
		case staticSubject:
			whose.target, whose.static = s.parts[1], true
		case endpointSubject:
			whose.collector = ""
		}
		if key != whose {
			t.Fatalf("the key of %+v is said to be of the collector %q, and of the static target %q: %v; want %q, and %q: %v", s, key.collector, key.target, key.static, whose.collector, whose.target, whose.static)
		}
		if s.kind == addressSubject && s.aspect != "" {
			if later := failureKey(s.parts[0], s.parts[1], s.parts[2]).aspect(s.aspect); later != key {
				t.Fatalf("the key of %+v made with its aspect is %q, and with the aspect after it %q", s, key.bytes, later.bytes)
			}
		}
		kinds[s.kind]++
		forms[string(s.aspect)+strconv.FormatBool(s.rule)]++
		if strings.Contains(strings.Join(s.parts[:], ""), "\x00") {
			nuls++
		}
		if !s.made() {
			continue
		}
		if s.plain() {
			plain++
		}
	}
	for _, kind := range []byte{probeSubject, staticSubject, addressSubject, endpointSubject} {
		if kinds[kind] < len(keys)/8 {
			t.Errorf("only %d of the %d subjects are of the kind %c", kinds[kind], len(keys), kind)
		}
	}
	if len(forms) != len(logAspects)+2 {
		t.Errorf("the subjects have %d forms, want each aspect, a rule and the subject's own: %v", len(forms), forms)
	}
	for form, made := range forms {
		if made < len(keys)/40 {
			t.Errorf("only %d of the %d subjects are of the form %q", made, len(keys), form)
		}
	}
	if floor := alloctest.UnlessRaced(300000, 60000); len(keys) < floor/2 || plain < floor/100 || nuls < floor/4 {
		t.Errorf("%d subjects that differ, %d plain ones the exporter makes keys of and %d with a NUL in a part: the generator shows too little", len(keys), plain, nuls)
	}
	if alloctest.RaceDetector {
		// The race detector changes what is allocated.
		return
	}
	long := strings.Repeat("http://a.example/", 20)
	probe := upstreamProbe{failure: probeFailureKey("web", long, hex)}
	var kept subjectKey
	for _, key := range []struct {
		what string
		most float64
		make func()
	}{
		{"a probe", 1, func() { kept = probeFailureKey("web", long, hex) }},
		{"a static target", 1, func() { kept = staticTargetKey("web", "store") }},
		{"what a trip found", 1, func() { kept = failureKey("web", long, "a.prom") }},
		{"an aspect of what a trip found", 1, func() { kept = aspectKey("web", long, "", utf8Aspect) }},
		{"the endpoint's metric", 1, func() { kept = staticClashKey("store", "demo_value") }},
		{"a trip of a probe that has its key", 0, func() { kept = probe.failureKey() }},
	} {
		if allocs := alloctest.AllocsAtMost(100, key.most, key.make); allocs > key.most {
			t.Errorf("the key of %s is made in %v allocations, want %v", key.what, allocs, key.most)
		}
	}
	if kept != probe.failure {
		t.Errorf("a probe that has its key gives the key %q for its trip, want its own %q", kept.bytes, probe.failure.bytes)
	}
}

// withoutLineTime leaves a line's time out.
func withoutLineTime(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.TimeKey {
		return slog.Attr{}
	}
	return a
}
