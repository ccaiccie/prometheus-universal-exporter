package decode

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"testing"
)

// yamlAnchorsInAMappingWrittenTwice is a document whose anchors are written
// in a mapping with a key written twice, which is read no further, each a
// sequence of an alias of the one before it, and the last aliased outside:
// looked through from that alias, each anchor is met in the one after it.
func yamlAnchorsInAMappingWrittenTwice(anchors int) string {
	var doc strings.Builder
	doc.WriteString("x:\n  d: 1\n  d: 2\n  c:\n  - &a0 [x]\n")
	for i := 1; i <= anchors; i++ {
		fmt.Fprintf(&doc, "  - &a%d [*a%d]\n", i, i-1)
	}
	fmt.Fprintf(&doc, "y: *a%d\n", anchors)
	return doc.String()
}

// yamlStacks is how much memory the goroutines' stacks take.
func yamlStacks() uint64 {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/stacks:bytes"}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}

// yamlStackOf is how much the stacks grew by while a call ran, on a
// goroutine of its own, which starts with a few kilobytes.
//
// No collection runs while the call does. A stack that is outgrown is given
// back at once only while none is running: during one it is kept until the
// collection ends, and a call that ended first was measured with the stacks
// it had outgrown beside the one it had, 24 MB and 32 MB for a stack of 16.
// That happened where a collection lasted from the stack's last doublings
// to the end of the call, which is seldom on a quiet machine and was the
// failure of a busy one. The collection in progress is finished first, which also
// gives back the stacks that goroutines before this one left; the heap
// grows by what the call allocates and is collected afterwards.
func yamlStackOf(call func()) uint64 {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	grown := make(chan uint64)
	go func() {
		before := yamlStacks()
		call()
		grown <- max(yamlStacks(), before) - before
	}()
	return <-grown
}

// How much text the problems of a document come to is added up with what
// each alias stands for, in a stack no deeper than the document is nested:
// 40,000 anchors written in a mapping with a key written twice, each a
// sequence of an alias of the one before, are met one inside the other from
// the alias of the last, and were a call each, an 8 MB stack for an 860 kB
// body and more than a goroutine may have for a larger one, which no recover
// catches. Looking through the document, and decoding it, now takes under 2
// MB; and the document comes to the text it came to, one key written twice.
// The document, a chain far deeper than a response may nest, is now refused for
// its depth before it is decoded (adding up the depth is as shallow a stack as
// adding up the problems), where it was refused for its aliases.
func TestTheProblemsOfAYAMLDocumentAreAddedUpInAStackNoDeeperThanItIsNested(t *testing.T) {
	anchors := 40000
	if raceDetector {
		anchors = 10000
	}
	body := yamlAnchorsInAMappingWrittenTwice(anchors)
	root := parsedYAML(t, body)
	var text uint64
	looking := yamlStackOf(func() {
		learnt := yamlLearnt{large: yamlLargeMapping}
		learnt.learn(root, true)
		if learnt.way(root) != yamlByLibrary {
			t.Error("the document is not the library's to decode")
		}
		text = learnt.listed(root)
	})
	if text != yamlProblemText+1 {
		t.Errorf("the problems come to %d bytes of text, want the %d of one key written twice", text, yamlProblemText+1)
	}
	var err error
	decoding := yamlStackOf(func() { _, err = decodeYAML([]byte(body)) })
	if !isYAMLTooDeep(err) {
		t.Errorf("the document is refused with %v, want its depth", err)
	}
	if !raceDetector && (looking > 1<<20 || decoding > 2<<20) {
		t.Errorf("looking through %d anchors that each hold the one before grew the stack by %d kB, and decoding the document by %d kB, want under 1 MB and 2 MB", anchors, looking>>10, decoding>>10)
	}
}
