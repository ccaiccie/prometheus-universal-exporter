package decode

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
	"gopkg.in/yaml.v3"
)

// yamlMergedKeys is a mapping of so many different keys in block style under
// a key and an anchor of that name, each `k<i>: <i>`, from the key numbered
// from on.
func yamlMergedKeys(name string, from, count int) string {
	var doc strings.Builder
	fmt.Fprintf(&doc, "%s: &%s\n", name, name)
	for i := from; i < from+count; i++ {
		fmt.Fprintf(&doc, "  k%06d: %d\n", i, i)
	}
	return doc.String()
}

// yamlMergeDocument is a document a merge of a large mapping is measured
// and compared with, and how many mappings as large as its first it decodes
// into, its merges counted.
type yamlMergeDocument struct {
	name, body string
	mappings   float64
}

// yamlMergeDocuments are a mapping of so many keys under an anchor beside a
// small mapping, the same with the small mapping merging the large one, and
// with the merged pairs written out in it; several small mappings that each
// merge the large one, four of them, or two of a mapping of more than 50,000
// keys, whose aliases the library refuses at four; two large mappings that
// share half their keys, and a small one that merges a list of both; and a
// large mapping without and with a merge of a small one that has one of its
// keys.
func yamlMergeDocuments(keys int) []yamlMergeDocument {
	base := yamlMergedKeys("base", 0, keys)
	other := yamlMergedKeys("other", keys/2, keys)
	var own strings.Builder
	for i := range keys {
		fmt.Fprintf(&own, "  own%06d: %d\n", i, i)
	}
	several := 4
	if keys > 50000 {
		several = 2
	}
	var merges strings.Builder
	for i := range several {
		fmt.Fprintf(&merges, "copy%d:\n  <<: *base\n  extra: %d\n", i, i)
	}
	small := "small: &small {a: 1, b: 2, own000005: theirs}\nlarge:\n"
	return []yamlMergeDocument{
		{"no-merge", base + "copy:\n  extra: 1\n", 1},
		{"one-merge", base + "copy:\n  <<: *base\n  extra: 1\n", 2},
		{"written-out", base + strings.Replace(base, "base: &base", "copy:", 1) + "  extra: 1\n", 2},
		{fmt.Sprintf("%d-merges", several), base + merges.String(), float64(1 + several)},
		{"two-sources/no-merge", base + other + "copy:\n  extra: 1\n", 2},
		{"two-sources", base + other + "copy:\n  <<: [*base, *other]\n  extra: 1\n", 3.5},
		{"large-merges-small/no-merge", small + own.String(), 1},
		{"large-merges-small", small + own.String() + "  <<: *small\n", 1},
	}
}

// A merge of a large mapping costs no more than the mapping does: decoding
// a parsed document of a mapping of 5,000 keys and a small one that merges
// it allocates no more than twice the bytes of the same document without
// the merge, and no more than two and a quarter times the allocations; with
// four small mappings that each merge it, no more than five times the bytes
// and six times the allocations. A call of the library for each merged key
// and one for each value were 2.7 times the bytes and 3.5 times the
// allocations, and 7.7 and 11 times for the four; in runs it is 1.7 and 2.0
// times, and 3.8 and 5.1. The factors of a mapping of 5,000 keys are those
// of one of 20,000 within half of a hundredth of them, either way: what a
// pair allocates does not depend on how many there are, and a map of four
// times the keys is as full.
//
// And the library is called for a run of merged pairs, not for a pair: for
// the keys of 128 pairs and for their values, two calls for every 128 keys
// of each merge beside the one for every 128 keys of the mapping itself,
// where it was two for every merged pair. Under the race detector, which no
// allocation is measured under, the mapping is of 1,000 keys and the calls
// are counted alike.
func TestAMergeOfALargeYAMLMappingCostsNoMoreThanTheMapping(t *testing.T) {
	keys := alloctest.UnlessRaced(5000, 1000)
	var alone float64
	var memoryAlone uint64
	for _, document := range yamlMergeDocuments(keys) {
		switch document.name {
		case "no-merge":
			if !raceDetector {
				root := parsedYAML(t, document.body)
				alone, memoryAlone = alloctest.Once(2, func() { yamlWith(root, yamlLargeMapping, nil) })
			}
			continue
		case "one-merge", "4-merges":
		default:
			continue
		}
		root := parsedYAML(t, document.body)
		merges := int(document.mappings) - 1
		hands, longest := 0, 0
		got := yamlWith(root, yamlLargeMapping, func(handed *yaml.Node) {
			hands++
			if handed.Kind == yaml.SequenceNode {
				longest = max(longest, len(handed.Content))
			}
		})
		if most := (1+2*merges)*(keys/yamlLargeMapping+1) + 4*(merges+1); got.err != nil || hands > most || longest > yamlLargeMapping {
			t.Errorf("%s: the library was handed %d parts, the longest a sequence of %d items, want at most %d parts of %d: %v", document.name, hands, longest, most, yamlLargeMapping, got.err)
		}
		if raceDetector {
			continue
		}
		mostMemory := uint64(1+merges) * memoryAlone
		if memory := alloctest.BytesAtMost(1, mostMemory, func() { yamlWith(root, yamlLargeMapping, nil) }); memory > mostMemory {
			t.Errorf("%s: decoding the document allocates %d bytes, and without the merge %d: more than %d times as much", document.name, memory, memoryAlone, 1+merges)
		}
		most := (1 + 1.25*float64(merges)) * alone
		if now := alloctest.AllocsAtMost(1, most, func() { yamlWith(root, yamlLargeMapping, nil) }); now > most {
			t.Errorf("%s: decoding the document allocates %.0f times, and without the merge %.0f: more than %.2f times as often", document.name, now, alone, most/alone)
		}
	}
	if !raceDetector && alone == 0 {
		t.Error("the document without the merge was not measured")
	}
}

// BenchmarkYAMLMerge is the decoding of a document with a merge of a large
// mapping, of 20,000 and of 200,000 keys, beside the same document without
// the merge and with the merged pairs written out: time, and bytes and
// allocations to be divided by the bytes of the body, which are reported.
func BenchmarkYAMLMerge(b *testing.B) {
	for _, keys := range []int{20000, 200000} {
		for _, document := range yamlMergeDocuments(keys) {
			body := []byte(document.body)
			b.Run(fmt.Sprintf("keys=%d/%s", keys, document.name), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := decodeYAML(body); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(len(body)), "body-bytes")
			})
		}
	}
}
