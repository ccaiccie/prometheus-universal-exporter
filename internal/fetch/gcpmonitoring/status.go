package gcpmonitoring

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// What the status page's Cloud Monitoring section shows: the calls and
// series of each project charged, over the last minute and hour, which
// say what the reads cost; each target's last scrape; and the listings
// kept.

// pricePerMillion is the list price of a million series returned, since
// October 2, 2025, which the page names with the estimate it makes. A read
// that returns no series is billed as one; a listing of types is not
// billed.
const (
	pricePerMillion = 0.50
	priceSince      = "October 2, 2025"
)

// minuteCounts are a project's counts in one minute.
type minuteCounts struct {
	minute                  int64 // Unix minutes
	calls, series, refusals int64
	// billed are the series the reads are billed for: each call's series,
	// or one for a call that returned none.
	billed int64
}

// chargedCounts are the counts of a project charged, a minute each, the
// last hour's.
type chargedCounts struct {
	minutes [60]minuteCounts
}

func (c *chargedCounts) at(now time.Time) *minuteCounts {
	minute := now.Unix() / 60
	m := &c.minutes[minute%60]
	if m.minute != minute {
		*m = minuteCounts{minute: minute}
	}
	return m
}

// sums are the counts of the last minute, and of the last hour.
func (c *chargedCounts) sums(now time.Time) (minute, hour minuteCounts) {
	current := now.Unix() / 60
	for _, m := range c.minutes {
		if m.minute <= current-60 || m.minute > current {
			continue
		}
		hour.calls += m.calls
		hour.series += m.series
		hour.billed += m.billed
		hour.refusals += m.refusals
		if m.minute == current {
			minute = m
		}
	}
	return minute, hour
}

// targetStatus is a target's last scrape.
type targetStatus struct {
	at                                 time.Time
	read, charged                      string
	typesRead, typesListed             int
	calls, series, duplicates, dropped int64
	slowest                            string
	slowestSeconds                     float64
	errors                             []string
}

var status = struct {
	mu      sync.Mutex
	charged map[string]*chargedCounts
	targets map[[2]string]*targetStatus
}{charged: map[string]*chargedCounts{}, targets: map[[2]string]*targetStatus{}}

// statusNow is the clock of the counts; a test sets it.
var statusNow = time.Now

// countCall counts a call to host billed to project, and whether it was
// answered 429.
func countCall(project string, refused bool) {
	status.mu.Lock()
	defer status.mu.Unlock()
	c := status.charged[project]
	if c == nil {
		c = &chargedCounts{}
		status.charged[project] = c
	}
	m := c.at(statusNow())
	m.calls++
	if refused {
		m.refusals++
	}
}

// countSeries counts the series a read's call billed to project returned,
// and those it is billed for, one at least.
func countSeries(project string, n int64) {
	status.mu.Lock()
	defer status.mu.Unlock()
	if c := status.charged[project]; c != nil {
		m := c.at(statusNow())
		m.series += n
		m.billed += max(n, 1)
	}
}

// recordTarget keeps how a target's last scrape went, and drops the
// targets not scraped for targetStatusTTL.
func recordTarget(collector string, doc *document, charged, read string) {
	t := &targetStatus{at: statusNow(), read: read, charged: charged, typesListed: len(doc.Types), calls: doc.Calls, series: doc.SeriesReturned, duplicates: doc.Duplicates, dropped: doc.Dropped, errors: slices.Clone(doc.Errors)}
	for _, r := range doc.Types {
		if r.Error == "" {
			t.typesRead++
		}
		if r.Seconds > t.slowestSeconds {
			t.slowest, t.slowestSeconds = r.Type, r.Seconds
		}
	}
	status.mu.Lock()
	defer status.mu.Unlock()
	for key, other := range status.targets {
		if other.at.Before(t.at.Add(-targetStatusTTL)) {
			delete(status.targets, key)
		}
	}
	status.targets[[2]string{collector, doc.Target}] = t
}

// targetStatusTTL is how long a target's last scrape is shown: a target
// that discovery no longer finds goes from the page after it.
const targetStatusTTL = 24 * time.Hour

// keepStatus drops the targets of the collectors keep does not keep, and
// the projects charged that no call has been for in an hour.
func keepStatus(keep func(collector string) bool) {
	status.mu.Lock()
	defer status.mu.Unlock()
	for key := range status.targets {
		if !keep(key[0]) {
			delete(status.targets, key)
		}
	}
	now := statusNow()
	for project, c := range status.charged {
		if _, hour := c.sums(now); hour.calls == 0 {
			delete(status.charged, project)
		}
	}
}

// statusSection is the type's section of the status page, nil without a
// gcpmonitoring collector in force.
func statusSection(collectors []model.Collector, now time.Time) *fetch.StatusSection {
	names := map[string]bool{}
	for i := range collectors {
		if collectors[i].Request.Type == fetch.RequestTypeGCPMonitoring {
			names[collectors[i].Name] = true
		}
	}
	if len(names) == 0 {
		return nil
	}
	section := &fetch.StatusSection{
		Type:  fetch.RequestTypeGCPMonitoring,
		ID:    "gcpmonitoring",
		Title: "Cloud Monitoring",
		About: "What this instance's gcpmonitoring collectors read of Cloud Monitoring: the calls and series of each project billed, which say what the reads cost; each target's last scrape; and the listings of prefixes kept.",
	}
	section.Tables = append(section.Tables, projectsTable(now), targetsTable(names, now), listingsTable(now))
	return section
}

// projectsTable is a row for each project billed in the last hour.
func projectsTable(now time.Time) fetch.StatusTable {
	t := fetch.StatusTable{
		Name:    "projects",
		Caption: fmt.Sprintf("Each project billed: its calls and the series they returned, over the last minute and hour, and the series billed in a month at the last hour's rate, a read that returns none billed as one, with their cost at the list price of $%.2f for a million series since %s, the billing account's free first million not taken off. An estimate of this instance's reads, not a bill.", pricePerMillion, priceSince),
		Columns: []string{"Project billed", "Calls, last minute", "Calls, last hour", "Answered 429, last hour", "Series, last hour", "Series billed a month at that rate", "Cost a month"},
		Empty:   "No call yet.",
	}
	status.mu.Lock()
	defer status.mu.Unlock()
	for _, project := range model.SortedKeys(status.charged) {
		minute, hour := status.charged[project].sums(now)
		if hour.calls == 0 {
			continue
		}
		month := hour.billed * 24 * 30
		t.Rows = append(t.Rows, []fetch.StatusCell{
			{Text: project}, {Text: strconv.FormatInt(minute.calls, 10)}, {Text: strconv.FormatInt(hour.calls, 10)},
			{Text: strconv.FormatInt(hour.refusals, 10), Bad: hour.refusals > 0}, {Text: strconv.FormatInt(hour.series, 10)},
			{Text: strconv.FormatInt(month, 10)}, {Text: fmt.Sprintf("$%.2f", float64(month)/1e6*pricePerMillion)},
		})
	}
	return t
}

// targetsTable is a row for each target of the collectors in force that
// was scraped.
func targetsTable(collectors map[string]bool, now time.Time) fetch.StatusTable {
	t := fetch.StatusTable{
		Name:    "targets",
		Caption: "Each target's last scrape: the types it read of those listed, its calls and the series they returned, the duplicates and the series left out, its slowest type, and the types or prefixes it could not read.",
		Columns: []string{"Collector", "Target", "Last scrape", "Types read", "Calls", "Series", "Duplicates, left out", "Slowest type", "Errors"},
		Empty:   "No target scraped yet.",
	}
	status.mu.Lock()
	defer status.mu.Unlock()
	keys := make([][2]string, 0, len(status.targets))
	for key := range status.targets {
		if collectors[key[0]] {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b [2]string) int { return strings.Compare(a[0]+"\x00"+a[1], b[0]+"\x00"+b[1]) })
	for _, key := range keys {
		s := status.targets[key]
		target := fetch.StatusCell{Text: key[1]}
		if s.read != key[1] {
			target.Note = "read through " + s.read
		}
		slowest := fetch.StatusCell{Text: "—"}
		if s.slowest != "" {
			slowest = fetch.StatusCell{Text: s.slowest, Note: strconv.FormatFloat(s.slowestSeconds, 'f', 2, 64) + "s"}
		}
		errs := fetch.StatusCell{Text: strings.Join(s.errors, "\n"), Bad: len(s.errors) > 0, Long: true}
		t.Rows = append(t.Rows, []fetch.StatusCell{
			{Text: key[0]}, target,
			{Text: s.at.UTC().Format(time.RFC3339), Note: shortAge(now.Sub(s.at)) + " ago"},
			{Text: fmt.Sprintf("%d of %d", s.typesRead, s.typesListed)},
			{Text: strconv.FormatInt(s.calls, 10), Note: "billed to " + s.charged},
			{Text: strconv.FormatInt(s.series, 10)},
			{Text: fmt.Sprintf("%d, %d", s.duplicates, s.dropped)},
			slowest, errs,
		})
	}
	return t
}

// listingsTable is a row for each listing kept.
func listingsTable(now time.Time) fetch.StatusTable {
	t := fetch.StatusTable{
		Name:    "listings",
		Caption: "The listings of prefixes kept, each shared by the collectors and targets that list the same prefix of the same project, and the descriptors of the types read alone. A listing that failed to refresh stays in force until one succeeds.",
		Columns: []string{"Project", "Prefix or type", "Types", "Listed", "Expires", "Last failure"},
		Empty:   "No listing kept.",
	}
	listings.mu.Lock()
	defer listings.mu.Unlock()
	keys := make([]listingKey, 0, len(listings.kept))
	for key := range listings.kept {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b listingKey) int {
		return strings.Compare(a.name+"\x00"+a.prefix+"\x00"+a.credentials, b.name+"\x00"+b.prefix+"\x00"+b.credentials)
	})
	for _, key := range keys {
		l := listings.kept[key]
		what := fetch.StatusCell{Text: key.prefix}
		if metricType, single := strings.CutPrefix(key.prefix, "="); single {
			what = fetch.StatusCell{Text: metricType, Note: "one type"}
		} else if key.activeOnly {
			what.Note = "active only"
		}
		expires := fetch.StatusCell{Text: "in " + shortAge(l.expires.Sub(now))}
		if !now.Before(l.expires) {
			expires = fetch.StatusCell{Text: "expired", Note: "listed again at the next scrape"}
		}
		failure := fetch.StatusCell{Text: "—"}
		if l.err != "" {
			failure = fetch.StatusCell{Text: l.err, Note: l.failed.UTC().Format(time.RFC3339), Bad: true, Long: true}
		}
		t.Rows = append(t.Rows, []fetch.StatusCell{
			{Text: key.name}, what, {Text: strconv.Itoa(len(l.types))},
			{Text: l.listed.UTC().Format(time.RFC3339), Note: shortAge(now.Sub(l.listed)) + " ago"},
			expires, failure,
		})
	}
	return t
}

// shortAge is a duration as the status page writes one, to the second.
func shortAge(d time.Duration) string {
	d = max(d, 0).Round(time.Second)
	s := d.String()
	for _, zero := range []string{"0s", "0m"} {
		if strings.HasSuffix(s, zero) && len(s) > len(zero) {
			s = strings.TrimSuffix(s, zero)
		}
	}
	return s
}
