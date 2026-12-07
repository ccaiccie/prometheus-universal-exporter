package gcpmonitoring

import (
	"fmt"
	"math"
	"net/url"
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
// say what the reads cost; the rate limits the calls are held to; each
// target's last scrape; and the listings kept.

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

// countCall counts a call billed to project, as it is made. A project
// billed for the first time drops those no call has been for in an hour.
func countCall(project string) {
	status.mu.Lock()
	defer status.mu.Unlock()
	now := statusNow()
	c := status.charged[project]
	if c == nil {
		dropUncharged(now)
		c = &chargedCounts{}
		status.charged[project] = c
	}
	c.at(now).calls++
}

// dropUncharged drops the projects no call has been for in an hour, under
// status.mu.
func dropUncharged(now time.Time) {
	for project, c := range status.charged {
		if _, hour := c.sums(now); hour.calls == 0 {
			delete(status.charged, project)
		}
	}
}

// countTooMany counts a call billed to project answered 429.
func countTooMany(project string) {
	status.mu.Lock()
	defer status.mu.Unlock()
	if c := status.charged[project]; c != nil {
		c.at(statusNow()).refusals++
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
	dropUncharged(statusNow())
}

// statusSection is the type's section of the status page, nil without a
// gcpmonitoring collector in force.
func statusSection(collectors []model.Collector, now time.Time) *fetch.StatusSection {
	names := map[string]bool{}
	var apis []string
	for i := range collectors {
		if collectors[i].Request.Type == fetch.RequestTypeGCPMonitoring {
			names[collectors[i].Name] = true
			if api := gcpRequest(&collectors[i]).APIURL; !slices.Contains(apis, api) {
				apis = append(apis, api)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	section := &fetch.StatusSection{
		Type:  fetch.RequestTypeGCPMonitoring,
		ID:    "gcpmonitoring",
		Title: "Cloud Monitoring",
		About: "What this instance's gcpmonitoring collectors read of Cloud Monitoring: the calls and series of each project billed, which say what the reads cost; the rate limits their calls are held to; each target's last scrape; and the listings of prefixes kept.",
	}
	section.Tables = append(section.Tables, projectsTable(now), rateLimitsTable(apis), targetsTable(names, now), listingsTable(now))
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

// rateLimitsTable is a row for each entry of rate_limits that the calls to
// one of apis are held to: its whole rate, this instance's share and the
// rate it gives, the turns left now, and the calls it held back.
func rateLimitsTable(apis []string) fetch.StatusTable {
	t := fetch.StatusTable{
		Name:    "rate_limits",
		Caption: "Each rate_limits entry the calls to Cloud Monitoring are held to: its whole rate, this instance's share of it with share: cluster, as the Target Allocator hands it, and the rate that gives; the calls it lets through at once now; and the calls that waited for their turn or were refused.",
		Columns: []string{"Entry", "Rate a second", "This instance's share", "Its rate a second", "Calls at once now", "Waited, refused"},
		Empty:   "No rate_limits entry holds the calls to Cloud Monitoring.",
	}
	seen := map[string]bool{}
	for _, api := range apis {
		u, err := url.Parse(api)
		if err != nil {
			continue
		}
		v, ok := fetch.HostRateLimitOf(u)
		if !ok || seen[v.Name] {
			continue
		}
		seen[v.Name] = true
		share := fetch.StatusCell{Text: "the whole rate", Note: "share: instance"}
		if v.Cluster {
			share = fetch.StatusCell{Text: percentText(v.Share), Note: "share: cluster"}
		}
		t.Rows = append(t.Rows, []fetch.StatusCell{
			{Text: v.Name, Note: strings.Join(v.Hosts, ", ")},
			{Text: rateText(v.RequestsPerSecond)},
			share,
			{Text: rateText(v.Rate), Note: fmt.Sprintf("burst %d", v.Burst)},
			{Text: strconv.FormatFloat(math.Floor(max(v.Turns, 0)), 'f', 0, 64)},
			{Text: fmt.Sprintf("%d, %d", v.Waited, v.Refused), Bad: v.Refused > 0},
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
			{Text: s.at.UTC().Format(time.RFC3339), Note: ageText(now.Sub(s.at)) + " ago"},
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
		expires := fetch.StatusCell{Text: "in " + ageText(l.expires.Sub(now))}
		if !now.Before(l.expires) {
			expires = fetch.StatusCell{Text: "expired", Note: "listed again at the next scrape"}
		}
		failure := fetch.StatusCell{Text: "—"}
		if l.err != "" {
			failure = fetch.StatusCell{Text: l.err, Note: l.failed.UTC().Format(time.RFC3339), Bad: true, Long: true}
		}
		t.Rows = append(t.Rows, []fetch.StatusCell{
			{Text: key.name}, what, {Text: strconv.Itoa(len(l.types))},
			{Text: l.listed.UTC().Format(time.RFC3339), Note: ageText(now.Sub(l.listed)) + " ago"},
			expires, failure,
		})
	}
	return t
}

// rateText, percentText and ageText are a rate, a share and an age as the
// status page writes them (pagekit's, which a request type may not
// import): a plain number to three decimal places at most, a percentage
// to one, and a duration to the second without its zero units.
func rateText(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) }

func percentText(share float64) string { return strconv.FormatFloat(share*100, 'f', 1, 64) + "%" }

func ageText(d time.Duration) string {
	d = max(d, 0).Round(time.Second)
	s := d.String()
	if d >= time.Minute { // as pagekit.Duration writes it
		s = strings.TrimSuffix(s, "m0s")
		if !strings.HasSuffix(s, "s") {
			s += "m"
		}
		s = strings.Replace(s, "h0m", "h", 1)
	}
	return s
}
