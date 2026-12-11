package exporter

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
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
// whole, alone. debugSeriesHeld bounds what the runs' series held take at
// once. Both are hooks so that a test can make them small.
var (
	debugSeriesPage = hook.New(1 << 20)
	debugSeriesHeld = hook.New(64 << 20)
)

// debugSeriesTTL is how long a run's series are held after the run.
const debugSeriesTTL = 10 * time.Minute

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
func debugSeriesPageOf(text string, from int) (page string, next int) {
	end := from + debugSeriesPage.Get()
	if end >= len(text) {
		return text[from:], 0
	}
	if cut := strings.LastIndexByte(text[from:end], '\n'); cut >= 0 {
		end = from + cut + 1
	} else if cut := strings.IndexByte(text[end:], '\n'); cut >= 0 && end+cut+1 < len(text) {
		end += cut + 1
	} else {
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
	text    string
	expires time.Time
}

// hold keeps text until debugSeriesTTL after now, letting go of the oldest
// held until it fits, and returns its id; "" when text alone is more than
// the store holds. What has expired is let go then, or debugSeriesTTL
// later, though no other run comes to hold more.
func (st *debugSeriesStore) hold(text string, now time.Time) string {
	if len(text) > debugSeriesHeld.Get() {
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
	st.dropLocked(now, len(text))
	st.held[id] = debugHeldSeries{text: text, expires: now.Add(debugSeriesTTL)}
	st.order = append(st.order, id)
	st.bytes += len(text)
	time.AfterFunc(debugSeriesTTL, func() {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.dropLocked(time.Now(), 0)
	})
	return id
}

// dropLocked lets go of the series held, oldest first, that have expired
// by now, and of more until room bytes more fit.
func (st *debugSeriesStore) dropLocked(now time.Time, room int) {
	for len(st.order) > 0 {
		oldest := st.order[0]
		if held := st.held[oldest]; st.bytes+room <= debugSeriesHeld.Get() && held.expires.After(now) {
			return
		}
		st.bytes -= len(st.held[oldest].text)
		delete(st.held, oldest)
		st.order = st.order[1:]
	}
}

// get is the text held under id, and false when none is or it has expired.
func (st *debugSeriesStore) get(id string, now time.Time) (string, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	held, ok := st.held[id]
	if !ok || !held.expires.After(now) {
		return "", false
	}
	return held.text, true
}

// pageSeries makes answer carry the first page of its series alone, and
// holds the rest, when they are more than one page.
func (s *Server) pageSeries(answer *debugAnswer, now time.Time) {
	text := answer.Series
	first, next := debugSeriesPageOf(text, 0)
	if next == 0 {
		return
	}
	answer.Series = first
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
	text, held := s.debugSeries.get(query.Get("id"), time.Now())
	if !held {
		writeDebugJSON(w, http.StatusGone, debugSeriesAnswer{Error: fmt.Sprintf("the series of that run are no longer held: a run's are held for %s, the most recent %d MiB of them; run it again", debugSeriesTTL, debugSeriesHeld.Get()>>20)})
		return
	}
	from, err := strconv.Atoi(query.Get("from"))
	if err != nil || from <= 0 || from >= len(text) || text[from-1] != '\n' {
		writeDebugJSON(w, http.StatusBadRequest, debugSeriesAnswer{Error: "from must be where a page of the run's series begins, as the answer before it says in next"})
		return
	}
	page, next := debugSeriesPageOf(text, from)
	writeDebugJSON(w, http.StatusOK, debugSeriesAnswer{Series: page, Next: next})
}
