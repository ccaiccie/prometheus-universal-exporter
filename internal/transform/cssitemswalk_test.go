package transform

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/decode"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// A css rule with items finds what its value and label selectors match
// within every item in one walk of the items (cssWithinItems), where it
// searched each item's subtree on its own before. These tests show that it
// costs the body, not the depth of nested items times the body, and that it
// finds what it found before.

// nestedItems is chains of div.i items, each depth deep, every one holding a
// span.v and the next item of its chain; the html parser takes no more than
// 512 open elements, so a deep document is many chains.
func nestedItems(chains, depth int, everyLevel bool) string {
	var b strings.Builder
	b.WriteString("<html><body>")
	for range chains {
		for level := range depth {
			if everyLevel || level == depth-1 {
				fmt.Fprintf(&b, `<div class="i"><span class="v">%d</span>`, level)
			} else {
				b.WriteString(`<div class="i">`)
			}
		}
		b.WriteString(strings.Repeat("</div>", depth))
	}
	b.WriteString("</body></html>")
	return b.String()
}

// decodedCSS is a body decoded for c, to run c's transform over it again
// and again.
func decodedCSS(t *testing.T, c *model.Collector, body string) (*decode.Decoded, *fetch.HTTPResponse) {
	t.Helper()
	r := &fetch.HTTPResponse{Body: []byte(body), Headers: http.Header{"Content-Type": {"text/html"}}}
	d, err := decode.Decode(r, c)
	if err != nil {
		t.Fatal(err)
	}
	return d, r
}

// Items nested in one another cost what their number does, not their depth
// times it: the same number of div.i items, every one holding a span.v, as
// chains twice as deep allocate no more than as chains half as deep. Before,
// each item's search copied out the matches of every item beneath it, and
// the deeper chains cost twice as many bytes (16.6 MB for 2,000 items 500
// deep against 8.6 MB 250 deep, and under 1 MB either way now); an item
// whose value matched only at the bottom of its chain took the depth's time
// too.
func TestCSSItemsNestedDeepCostWhatTheirNumberDoes(t *testing.T) {
	items := alloctest.UnlessRaced(2000, 800)
	deep := alloctest.UnlessRaced(500, 400)
	c := cssItemsCollector("div.i", "span.v")
	c.Metrics[0].ErrorMode = model.ErrorModeIgnore
	bytes := func(depth int) uint64 {
		d, r := decodedCSS(t, &c, nestedItems(items/depth, depth, true))
		_, each := alloctest.Allocations(2, func() {
			set, err := Transform(context.Background(), d, r, &c, "python3")
			// Only the innermost item of each chain has one span.v; every
			// other matches those of the items beneath it too.
			if err != nil || set == nil || len(set.Metrics) != items/depth {
				t.Fatalf("depth %d: err=%v set=%v", depth, err, set)
			}
		})
		return each
	}
	shallow, deeper := bytes(deep/2), bytes(deep)
	if deeper > shallow+shallow/4 {
		t.Fatalf("%d items %d deep allocated %d bytes, %d deep %d: more than the number of items accounts for", items, deep, deeper, deep/2, shallow)
	}
}
