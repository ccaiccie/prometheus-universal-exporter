package exporter

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/hook"
)

// A run's series can be far more than a page should take in one answer:
// a passed-through target's whole exposition, hundreds of thousands of
// series. /debug/run then answers the first page of them, whole lines up
// to debugSeriesPage bytes, and holds the rest for the page to ask for a
// page at a time at /debug/series, in order, as its table and text grow.
// What is held is bounded: debugSeriesHeld bytes in all, the oldest let go
// first, each for debugSeriesTTL. A run's series larger than that bound are
// not held at all: the page shows their first page and says where the rest
// are (/probe?debug=true).

// debugSeriesPath is where the page asks for a run's further series.
const debugSeriesPath = "/debug/series"

// debugSeriesPage is the most bytes of series an answer carries: about ten
// thousand series of a few labels each. A line longer than that is sent
// whole, alone. It is a hook so that a test can make small pages.
var debugSeriesPage = hook.New(1 << 20)

const (
	// debugSeriesHeld bounds what the runs' series held take at once.
	debugSeriesHeld = 64 << 20
	// debugSeriesTTL is how long a run's series are held after the run.
	debugSeriesTTL = 10 * time.Minute
)

// debugSeriesMore is what an answer says of the series it does not carry:
// how many bytes they come to in all, where the next page begins, and the
// id they are held under, "" when they are too large to be held.
type debugSeriesMore struct {
	ID    string `json:"id,omitempty"`
	Bytes int    `json:"bytes"`
	Next  int    `json:"next"`
}

// debugSeriesPageOf is the page of text that begins at from: whole lines,
// as many as debugSeriesPage holds, or one longer line alone. next is
// where the page after it begins, 0 when it is the last.
func debugSeriesPageOf(text []byte, from int) (page []byte, next int) {
	end := from + debugSeriesPage.Get()
	if end >= len(text) {
		return text[from:], 0
	}
	if cut := bytes.LastIndexByte(text[from:end], '\n'); cut >= 0 {
		end = from + cut + 1
	} else if cut := bytes.IndexByte(text[end:], '\n'); cut >= 0 {
		end += cut + 1
	} else {
		return text[from:], 0
	}
	if end == len(text) {
		return text[from:], 0
	}
	return text[from:end], end
}

// debugSeriesStore holds the series of the runs whose answers carry only
// their first page. The zero value holds none yet.
type debugSeriesStore struct {
	mu    sync.Mutex
	held  map[string]debugHeldSeries
	order []string
	bytes int
}

type debugHeldSeries struct {
	text    []byte
	expires time.Time
}

// hold keeps text until debugSeriesTTL after now, letting go of the oldest
// held until it fits, and returns its id; "" when text alone is more than
// the store holds.
func (st *debugSeriesStore) hold(text []byte, now time.Time) string {
	if len(text) > debugSeriesHeld {
		return ""
	}
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	id := hex.EncodeToString(raw[:])
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.held == nil {
		st.held = map[string]debugHeldSeries{}
	}
	for len(st.order) > 0 && (st.bytes+len(text) > debugSeriesHeld || !st.held[st.order[0]].expires.After(now)) {
		st.bytes -= len(st.held[st.order[0]].text)
		delete(st.held, st.order[0])
		st.order = st.order[1:]
	}
	st.held[id] = debugHeldSeries{text: text, expires: now.Add(debugSeriesTTL)}
	st.order = append(st.order, id)
	st.bytes += len(text)
	return id
}

// get is the text held under id, nil when none is or it has expired.
func (st *debugSeriesStore) get(id string, now time.Time) []byte {
	st.mu.Lock()
	defer st.mu.Unlock()
	held, ok := st.held[id]
	if !ok || !held.expires.After(now) {
		return nil
	}
	return held.text
}

// pageSeries makes answer carry the first page of its series alone, and
// holds the rest, when they are more than one page.
func (s *Server) pageSeries(answer *debugAnswer, now time.Time) {
	if len(answer.Series) <= debugSeriesPage.Get() {
		return
	}
	text := []byte(answer.Series)
	first, next := debugSeriesPageOf(text, 0)
	if next == 0 {
		return
	}
	answer.Series = string(first)
	answer.SeriesMore = &debugSeriesMore{ID: s.debugSeries.hold(text, now), Bytes: len(text), Next: next}
}

// debugSeriesAnswer is a page of a run's series: the text, whole lines,
// and where the next page begins, 0 after the last.
type debugSeriesAnswer struct {
	Series string `json:"series,omitempty"`
	Next   int    `json:"next,omitempty"`
	Error  string `json:"error,omitempty"`
}

// debugSeriesHandler answers GET /debug/series?id=<id>&from=<byte>, a page
// of the series held under id, from a byte where a page begins, as the
// answer before it said. It is the page's, as a run is (debugSameOrigin).
func (s *Server) debugSeriesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeDebugJSON(w, http.StatusMethodNotAllowed, debugSeriesAnswer{Error: "use GET to read a run's series"})
		return
	}
	if err := debugSameOrigin(r); err != nil {
		writeDebugJSON(w, http.StatusForbidden, debugSeriesAnswer{Error: err.Error()})
		return
	}
	query := r.URL.Query()
	text := s.debugSeries.get(query.Get("id"), time.Now())
	if text == nil {
		writeDebugJSON(w, http.StatusGone, debugSeriesAnswer{Error: fmt.Sprintf("the series of that run are no longer held: a run's are held for %s, the most recent %d MiB of them; run it again", debugSeriesTTL, debugSeriesHeld>>20)})
		return
	}
	from, err := strconv.Atoi(query.Get("from"))
	if err != nil || from <= 0 || from >= len(text) || text[from-1] != '\n' {
		writeDebugJSON(w, http.StatusBadRequest, debugSeriesAnswer{Error: "from must be where a page of the run's series begins, as the answer before it says in next"})
		return
	}
	page, next := debugSeriesPageOf(text, from)
	writeDebugJSON(w, http.StatusOK, debugSeriesAnswer{Series: string(page), Next: next})
}
