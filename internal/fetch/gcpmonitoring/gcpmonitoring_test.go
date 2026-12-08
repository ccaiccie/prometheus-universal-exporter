package gcpmonitoring

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/gcpmonitoringtest"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// now is the time the tests' scrapes are at.
var now = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

// at is now minus ago, as the API writes a time.
func at(ago time.Duration) string { return now.Add(-ago).Format(time.RFC3339) }

// freshState forgets what the package keeps between scrapes and sets its
// clocks to now, until the test ends.
func freshState(t *testing.T) {
	t.Helper()
	reset := func() {
		listings.mu.Lock()
		listings.kept, listings.locks = map[listingKey]*listing{}, map[listingKey]*sync.Mutex{}
		listings.mu.Unlock()
		keepDeltas(func(string) bool { return false })
		keepCounts(func(string) bool { return false })
		fetch.ForgetSharedGCPTokens(func(string) bool { return false })
		status.mu.Lock()
		status.charged, status.targets = map[string]*chargedCounts{}, map[targetKey]*targetStatus{}
		status.mu.Unlock()
	}
	reset()
	scrapeNow, listingsNow = func() time.Time { return now }, func() time.Time { return now }
	t.Cleanup(func() {
		reset()
		scrapeNow, listingsNow = time.Now, time.Now
	})
}

// gcpCollector is a validated collector reading api, edited by edit first.
func gcpCollector(t *testing.T, api *gcpmonitoringtest.API, edit func(*model.Collector, *GCPMonitoringConfig)) *model.Collector {
	t.Helper()
	c := &model.Collector{Name: "gcp", Request: model.RequestConfig{Type: fetch.RequestTypeGCPMonitoring}}
	own := GCPMonitoringConfig{APIURL: api.URL, Metrics: []Metric{{Prefix: "compute.googleapis.com/"}}}
	if edit != nil {
		edit(c, &own)
	}
	c.Request.Own = own
	if err := fetch.ValidateRequest(c); err != nil {
		t.Fatal(err)
	}
	return c
}

// scrape scrapes target with c, with params as its probe parameters.
func scrape(t *testing.T, c *model.Collector, target string, params map[string]string) (*fetch.HTTPResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return fetch.FetchCollector(ctx, target, c, fetch.RequestOverrides{Params: params}, nil)
}

// scrapeDoc scrapes and reads the answer's document.
func scrapeDoc(t *testing.T, c *model.Collector, target string, params map[string]string) document {
	t.Helper()
	resp, err := scrape(t, c, target, params)
	if err != nil {
		t.Fatal(err)
	}
	var doc document
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		t.Fatalf("%v in %s", err, resp.Body)
	}
	return doc
}

// computeAPI is a stand-in with three compute types in project prod-a, one
// of them without recent data, and a series of each type that has.
func computeAPI(t *testing.T) *gcpmonitoringtest.API {
	t.Helper()
	api := gcpmonitoringtest.Start(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Descriptors["prod-a"] = []gcpmonitoringtest.Descriptor{
			{Type: "compute.googleapis.com/instance/cpu/utilization", Kind: "GAUGE", ValueType: "DOUBLE", Unit: "10^2.%", Description: "CPU utilization.", IngestDelay: "240s", Active: true},
			{Type: "compute.googleapis.com/instance/disk/read_ops_count", Kind: "DELTA", ValueType: "INT64", Unit: "1", Active: true},
			{Type: "compute.googleapis.com/instance/uptime", Kind: "GAUGE", ValueType: "DOUBLE", Unit: "s", Active: false},
		}
		a.Series = []gcpmonitoringtest.Series{
			gcpmonitoringtest.Gauge("prod-a", "compute.googleapis.com/instance/cpu/utilization", "gce_instance", map[string]string{"instance_name": "web-1"}, 0.25, at(5*time.Minute)),
		}
	})
	return api
}

// A scrape lists the types under each prefix, every page, only those with
// recent data, reads each with a token, the project's filter and a window
// ending the type's ingest delay ago, and answers the newest point of each
// series with its project.
func TestAScrapeListsAPrefixAndReadsEachActiveType(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	doc := scrapeDoc(t, gcpCollector(t, api, nil), "projects/prod-a", nil)
	if len(doc.Errors) > 0 {
		t.Fatal(doc.Errors)
	}
	if len(doc.Series) != 1 || doc.Series[0].ProjectID != "prod-a" || doc.Series[0].Value != 0.25 || doc.Series[0].MetricLabels["instance_name"] != "web-1" {
		t.Fatalf("series %+v", doc.Series)
	}
	var types []string
	for _, r := range doc.Types {
		types = append(types, r.Type)
	}
	if want := []string{"compute.googleapis.com/instance/cpu/utilization", "compute.googleapis.com/instance/disk/read_ops_count"}; !slices.Equal(types, want) {
		t.Errorf("types read %v, want %v: the inactive one is not", types, want)
	}
	var lists, reads int
	for _, call := range api.Calls() {
		if call.Header.Get("Authorization") != "Bearer token-1" {
			t.Errorf("%s carried %q", call.Path, call.Header.Get("Authorization"))
		}
		switch call.Path {
		case "/v3/projects/prod-a/metricDescriptors":
			lists++
			if call.Query.Get("activeOnly") != "true" {
				t.Errorf("listed without activeOnly: %v", call.Query)
			}
		case "/v3/projects/prod-a/timeSeries":
			reads++
			if !strings.Contains(call.Query.Get("filter"), `project = "prod-a"`) {
				t.Errorf("read %q without the project", call.Query.Get("filter"))
			}
			if strings.Contains(call.Query.Get("filter"), "cpu/utilization") && call.Query.Get("interval.endTime") != at(4*time.Minute) {
				t.Errorf("the window ends at %s, want the ingest delay of 240s before now", call.Query.Get("interval.endTime"))
			}
		}
	}
	if lists != 1 || reads != 2 || doc.Calls != 3 {
		t.Errorf("%d listings, %d reads, %d calls; want 1, 2 and 3", lists, reads, doc.Calls)
	}
}

// A listing of many types is read page after page.
func TestAListingFollowsItsPages(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) { a.PageSize = 1 })
	doc := scrapeDoc(t, gcpCollector(t, api, nil), "prod-a", nil)
	if len(doc.Types) != 2 {
		t.Fatalf("types %+v, want both active types over two pages", doc.Types)
	}
}

// active_only false lists every type.
func TestActiveOnlyFalseListsEveryType(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	doc := scrapeDoc(t, gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.ActiveOnly = new(bool) }), "prod-a", nil)
	if len(doc.Types) != 3 {
		t.Fatalf("types %+v, want all three", doc.Types)
	}
}

// With scope scope, one read of a scoping project gives the series of
// every project its metrics scope monitors, each with its own project_id.
func TestScopeScopeReadsEveryMonitoredProject(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Scopes["eu-monitoring"] = []string{"prod-a", "prod-b"}
		a.Series = append(a.Series, gcpmonitoringtest.Gauge("prod-b", "compute.googleapis.com/instance/cpu/utilization", "gce_instance", map[string]string{"instance_name": "db-1"}, 0.5, at(5*time.Minute)))
	})
	doc := scrapeDoc(t, gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.Scope = scopeScope }), "projects/eu-monitoring", nil)
	var projects []string
	for _, s := range doc.Series {
		projects = append(projects, s.ProjectID)
	}
	slices.Sort(projects)
	if !slices.Equal(projects, []string{"prod-a", "prod-b"}) {
		t.Errorf("projects %v, want each series' own", projects)
	}
	for _, call := range api.Calls() {
		if strings.Contains(call.Query.Get("filter"), "project =") {
			t.Errorf("scope scope read %q", call.Query.Get("filter"))
		}
	}
}

// With via, a project is read through its scoping project: the calls name
// the scoping project, and the filter the target.
func TestViaReadsAProjectThroughItsScopingProject(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Descriptors["eu-monitoring"] = a.Descriptors["prod-a"]
		a.Scopes["eu-monitoring"] = []string{"prod-a"}
	})
	doc := scrapeDoc(t, gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.Via = "{{param_region}}-monitoring" }), "prod-a", map[string]string{"param_region": "eu"})
	if doc.Read != "projects/eu-monitoring" || len(doc.Series) != 1 {
		t.Fatalf("read %s, series %+v", doc.Read, doc.Series)
	}
	for _, call := range api.Calls() {
		if !strings.HasPrefix(call.Path, "/v3/projects/eu-monitoring/") {
			t.Errorf("called %s", call.Path)
		}
	}
}

// A prefix, a type and a filter may hold placeholders, whose values may not
// change the filter.
func TestPlaceholdersChooseWhatIsRead(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics = []Metric{{Prefix: "{{param_prefix}}", Filter: `resource.labels.zone = starts_with("{{param_zone}}")`}}
	})
	doc := scrapeDoc(t, c, "prod-a", map[string]string{"param_prefix": "compute.googleapis.com/instance/cpu/", "param_zone": "europe-"})
	if len(doc.Types) != 1 {
		t.Fatalf("types %+v, want the cpu type alone", doc.Types)
	}
	calls := api.Calls()
	if f := calls[len(calls)-1].Query.Get("filter"); !strings.Contains(f, `(resource.labels.zone = starts_with("europe-"))`) {
		t.Errorf("filter %q", f)
	}
	if _, err := scrape(t, c, "prod-a", map[string]string{"param_prefix": "compute.googleapis.com/", "param_zone": `x") OR metric.type = starts_with("`}); err == nil || !strings.Contains(err.Error(), "could change the filter") {
		t.Errorf("err=%v, want the value refused", err)
	}
}

// A filled placeholder is held to what a written value is, so a parameter
// cannot make a call name another path of the API.
func TestFilledPlaceholdersAreHeldToWrittenValues(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics = []Metric{{Type: "{{param_type}}"}}
		r.UserProject = "{{param_user}}"
	})
	for _, params := range []map[string]string{
		{"param_type": "../../../v1/projects/x/secrets", "param_user": "billing-1"},
		{"param_type": "compute.googleapis.com/instance/cpu/utilization", "param_user": "../billing"},
		{"param_type": "compute.googleapis.com/instance/%2e%2e", "param_user": "billing-1"},
	} {
		if _, err := scrape(t, c, "prod-a", params); err == nil || !strings.Contains(err.Error(), "once its placeholders are filled") && !strings.Contains(err.Error(), "placeholders filled") {
			t.Errorf("%v: err=%v, want the value refused", params, err)
		}
	}
	for _, call := range api.Calls() {
		if strings.Contains(call.Path, "..") || strings.Contains(call.Path, "secrets") {
			t.Errorf("called %s", call.Path)
		}
	}
}

// A listing is kept for descriptor_ttl and shared by the collectors and
// targets that list the same prefix of the same project; once expired it
// is made again, and a refresh that fails keeps the listing before in
// force, saying so, for a minute before it is tried again.
func TestAListingIsKeptSharedAndRefreshed(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	listed := func() int {
		n := 0
		for _, call := range api.Calls() {
			if strings.HasSuffix(call.Path, "/metricDescriptors") {
				n++
			}
		}
		return n
	}
	one := gcpCollector(t, api, nil)
	other := gcpCollector(t, api, func(c *model.Collector, _ *GCPMonitoringConfig) { c.Name = "other" })
	scrapeDoc(t, one, "prod-a", nil)
	scrapeDoc(t, other, "projects/prod-a", nil)
	if listed() != 1 {
		t.Fatalf("%d listings, want one shared", listed())
	}
	listingsNow = func() time.Time { return now.Add(2 * time.Hour) }
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.RefuseList["compute.googleapis.com/"] = http.StatusServiceUnavailable
	})
	doc := scrapeDoc(t, one, "prod-a", nil)
	if listed() != 2 || len(doc.Types) != 2 || len(doc.Errors) != 1 || !strings.Contains(doc.Errors[0], "listing compute.googleapis.com/ failed, and the listing of") {
		t.Fatalf("%d listings, types %+v, errors %v", listed(), doc.Types, doc.Errors)
	}
	// The failed refresh is not tried again by every target at once, but
	// after a minute.
	scrapeDoc(t, other, "prod-a", nil)
	if listed() != 2 {
		t.Errorf("%d listings, want the failed one kept in force for a minute", listed())
	}
	listingsNow = func() time.Time { return now.Add(2*time.Hour + 2*time.Minute) }
	scrapeDoc(t, other, "prod-a", nil)
	if listed() != 3 {
		t.Errorf("%d listings, want it tried again after a minute", listed())
	}
}

// A listing that fails part way is never kept: the scrape says so, and the
// next one lists again from the start.
func TestAListingThatFailsPartWayIsNotKept(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) { a.PageSize, a.RefuseListFrom = 1, 1 })
	c := gcpCollector(t, api, nil)
	if _, err := scrape(t, c, "prod-a", nil); err == nil || !strings.Contains(err.Error(), "listing the types under compute.googleapis.com/") {
		t.Fatalf("err=%v, want the listing's failure", err)
	}
	api.Edit(func(a *gcpmonitoringtest.API) { a.RefuseListFrom = 0 })
	if doc := scrapeDoc(t, c, "prod-a", nil); len(doc.Types) != 2 {
		t.Errorf("types %+v, want both, listed again", doc.Types)
	}
}

// A type the API refuses is one of the document's errors, the others read;
// a 429, or every read refused, fails the scrape.
func TestARefusedTypeIsAnErrorAndA429FailsTheScrape(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	c := gcpCollector(t, api, nil)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.RefuseRead["compute.googleapis.com/instance/disk/read_ops_count"] = http.StatusForbidden
	})
	doc := scrapeDoc(t, c, "prod-a", nil)
	if len(doc.Series) != 1 || len(doc.Errors) != 1 || !strings.Contains(doc.Errors[0], "answered 403: REFUSED refused by the test") {
		t.Fatalf("series %d, errors %v", len(doc.Series), doc.Errors)
	}
	if n := collectorCount("gcp", "http_exporter_gcpmonitoring_refused_calls_total"); n != 1 {
		t.Errorf("%v refused calls counted, want 1", n)
	}
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.RefuseRead["compute.googleapis.com/instance/cpu/utilization"] = http.StatusTooManyRequests
	})
	if _, err := scrape(t, c, "prod-a", nil); err == nil || !strings.Contains(err.Error(), "answered 429") {
		t.Errorf("err=%v, want the 429 to fail the scrape", err)
	}
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.RefuseRead["compute.googleapis.com/instance/cpu/utilization"] = http.StatusForbidden
	})
	if _, err := scrape(t, c, "prod-a", nil); err == nil || !strings.Contains(err.Error(), "every read failed") {
		t.Errorf("err=%v, want every read refused to fail the scrape", err)
	}
}

// A 429 stops the reads still to come, which would be refused as it was,
// and the status page's row of the target says so.
func TestA429StopsTheReadsToCome(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.Concurrency = 1 })
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.RefuseRead["compute.googleapis.com/instance/cpu/utilization"] = http.StatusTooManyRequests
	})
	if _, err := scrape(t, c, "prod-a", nil); err == nil || !strings.Contains(err.Error(), "answered 429") {
		t.Fatalf("err=%v, want the 429 to fail the scrape", err)
	}
	status.mu.Lock()
	row := status.targets[targetKey{"gcp", "projects/prod-a", "compute.googleapis.com/"}]
	status.mu.Unlock()
	if row == nil || len(row.errors) != 1 || !strings.Contains(row.errors[0], "answered 429") {
		t.Errorf("status row %+v, want the scrape's 429", row)
	}
	for _, call := range api.Calls() {
		if strings.HasSuffix(call.Path, "/timeSeries") && strings.Contains(call.Query.Get("filter"), "read_ops_count") {
			t.Errorf("read %s after the 429", call.Query.Get("filter"))
		}
	}
}

// The targets that read one type of one project at once wait for one read
// of its descriptor, as those of one prefix wait for one listing.
func TestADescriptorIsReadOnceForTargetsAtOnce(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) { a.Delay = 50 * time.Millisecond })
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics = []Metric{{Type: "compute.googleapis.com/instance/cpu/utilization"}}
	})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { scrapeDoc(t, c, "prod-a", nil) })
	}
	wg.Wait()
	described := 0
	for _, call := range api.Calls() {
		if strings.Contains(call.Path, "/metricDescriptors/") {
			described++
		}
	}
	if described != 1 {
		t.Errorf("%d reads of the descriptor, want one", described)
	}
}

// A token Google refuses is dropped and another asked for, once.
func TestARefusedTokenIsAskedAgain(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	c := gcpCollector(t, api, nil)
	scrapeDoc(t, c, "prod-a", nil)
	api.Edit(func(a *gcpmonitoringtest.API) { a.RejectToken = "token-1" })
	listingsNow = func() time.Time { return now.Add(2 * time.Hour) }
	if doc := scrapeDoc(t, c, "prod-a", nil); len(doc.Errors) > 0 || len(doc.Series) != 1 {
		t.Fatalf("errors %v", doc.Errors)
	}
	if api.Tokens != 2 {
		t.Errorf("%d tokens, want a second after the first was refused", api.Tokens)
	}
}

// user_project is sent on every call as X-Goog-User-Project.
func TestTheUserProjectIsSentOnEveryCall(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	scrapeDoc(t, gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.UserProject = "projects/central" }), "prod-a", nil)
	for _, call := range api.Calls() {
		if call.Header.Get("X-Goog-User-Project") != "central" {
			t.Errorf("%s sent %q", call.Path, call.Header.Get("X-Goog-User-Project"))
		}
	}
}

// A series the API returns twice keeps its newest point and is counted;
// two series apart by a label stay apart, whatever their values hold.
func TestDuplicatesKeepTheNewestPointAndDistinctSeriesStayApart(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	cpu := "compute.googleapis.com/instance/cpu/utilization"
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Series = []gcpmonitoringtest.Series{
			gcpmonitoringtest.Gauge("prod-a", cpu, "gce_instance", map[string]string{"a": "x"}, 1, at(6*time.Minute)),
			gcpmonitoringtest.Gauge("prod-a", cpu, "gce_instance", map[string]string{"a": "x"}, 2, at(5*time.Minute)),
			gcpmonitoringtest.Gauge("prod-a", cpu, "gce_instance", map[string]string{"a": "x|b:y"}, 3, at(5*time.Minute)),
			gcpmonitoringtest.Gauge("prod-a", cpu, "gce_instance", map[string]string{"a": "x", "b": "y"}, 4, at(5*time.Minute)),
		}
	})
	doc := scrapeDoc(t, gcpCollector(t, api, nil), "prod-a", nil)
	var values []float64
	for _, s := range doc.Series {
		values = append(values, s.Value)
	}
	slices.Sort(values)
	if !slices.Equal(values, []float64{2, 3, 4}) || doc.Duplicates != 1 {
		t.Errorf("values %v, %d duplicates; want 2, 3 and 4, and 1", values, doc.Duplicates)
	}
	if got := collectorCount("gcp", "http_exporter_gcpmonitoring_duplicate_series_total"); got != 1 {
		t.Errorf("duplicates counted %v", got)
	}
}

// deltaSeries is a DELTA INT64 series with points of values at the ends
// given, newest first.
func deltaSeries(values []int, ends []string) gcpmonitoringtest.Series {
	points := make([]any, len(values))
	for i, v := range values {
		points[i] = map[string]any{"interval": map[string]any{"endTime": ends[i]}, "value": map[string]any{"int64Value": strconv.Itoa(v)}}
	}
	return gcpmonitoringtest.Series{Project: "prod-a", JSON: map[string]any{
		"metric": map[string]any{"type": "compute.googleapis.com/instance/disk/read_ops_count"}, "resource": map[string]any{"type": "gce_instance"},
		"metricKind": "DELTA", "valueType": "INT64", "points": points,
	}}
}

// With deltas counter, a DELTA series' points are summed into a counter
// across scrapes, each point once.
func TestDeltaPointsAreSummedIntoACounter(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Series = []gcpmonitoringtest.Series{deltaSeries([]int{3, 2}, []string{at(2 * time.Minute), at(3 * time.Minute)})}
	})
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics = []Metric{{Type: "compute.googleapis.com/instance/disk/read_ops_count"}}
	})
	if doc := scrapeDoc(t, c, "prod-a", nil); len(doc.Series) != 1 || doc.Series[0].Value != 5 {
		t.Fatalf("series %+v, want 5", doc.Series)
	}
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Series = []gcpmonitoringtest.Series{deltaSeries([]int{4, 3}, []string{at(1 * time.Minute), at(2 * time.Minute)})}
	})
	if doc := scrapeDoc(t, c, "prod-a", nil); len(doc.Series) != 1 || doc.Series[0].Value != 9 {
		t.Fatalf("series %+v, want 9: the point at 2m is added once", doc.Series)
	}
	gauge := gcpCollector(t, api, func(c *model.Collector, r *GCPMonitoringConfig) {
		c.Name, r.Deltas = "gauge", deltasGauge
		r.Metrics = []Metric{{Type: "compute.googleapis.com/instance/disk/read_ops_count"}}
	})
	if doc := scrapeDoc(t, gauge, "prod-a", nil); doc.Series[0].Value != 4 {
		t.Errorf("deltas gauge gave %v, want the newest point, 4", doc.Series[0].Value)
	}
}

// distributionAPI is a stand-in with a DISTRIBUTION gauge of linear
// buckets: 1 below 0, 2 in [0,10), 3 in [10,20), 4 at or above 20.
func distributionAPI(t *testing.T) *gcpmonitoringtest.API {
	t.Helper()
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Descriptors["prod-a"] = []gcpmonitoringtest.Descriptor{{Type: "loadbalancing.googleapis.com/https/total_latencies", Kind: "GAUGE", ValueType: "DISTRIBUTION", Unit: "ms", Description: "Latency.", Active: true}}
		a.Series = []gcpmonitoringtest.Series{{Project: "prod-a", JSON: map[string]any{
			"metric": map[string]any{"type": "loadbalancing.googleapis.com/https/total_latencies"}, "resource": map[string]any{"type": "https_lb_rule"},
			"metricKind": "GAUGE", "valueType": "DISTRIBUTION",
			"points": []any{map[string]any{"interval": map[string]any{"endTime": at(5 * time.Minute)}, "value": map[string]any{"distributionValue": map[string]any{
				"count": "10", "mean": 12.5,
				"bucketOptions": map[string]any{"linearBuckets": map[string]any{"numFiniteBuckets": 2, "width": 10, "offset": 0}},
				"bucketCounts":  []any{"1", "2", "3", "4"},
			}}}},
		}}}
	})
	return api
}

// A DISTRIBUTION is a histogram: cumulative buckets by their upper bound,
// +Inf the count, the sum the mean times the count.
func TestADistributionIsAHistogram(t *testing.T) {
	freshState(t)
	api := distributionAPI(t)
	doc := scrapeDoc(t, gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics = []Metric{{Prefix: "loadbalancing.googleapis.com/"}}
	}), "prod-a", nil)
	h := doc.Series[0].Distribution
	if h == nil || h.Count != 10 || h.Sum != 125 || len(h.Buckets) != 4 {
		t.Fatalf("histogram %+v", h)
	}
	counts := []float64{h.Buckets[0].Count, h.Buckets[1].Count, h.Buckets[2].Count, h.Buckets[3].Count}
	if !slices.Equal(counts, []float64{1, 3, 6, 10}) || h.Buckets[1].LE != 10 {
		t.Errorf("buckets %+v", h.Buckets)
	}
}

// With format stackdriver_exporter, the answer is Prometheus text in
// stackdriver_exporter's names: metric labels, then resource labels, unit,
// and the metadata labels asked for; one help per name, the type's
// description, after a comment naming the type it is of; a histogram for a
// distribution.
func TestStackdriverExporterNames(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Series[0].JSON["metadata"] = map[string]any{"systemLabels": map[string]any{"machine_type": "e2-small"}}
	})
	c := gcpCollector(t, api, func(c *model.Collector, r *GCPMonitoringConfig) {
		c.Request.Format, r.Timestamps = formatStackdriver, true
		r.MetadataLabels = []string{"system.machine_type"}
	})
	resp, err := scrape(t, c, "prod-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `# Cloud Monitoring's compute.googleapis.com/instance/cpu/utilization of gce_instance
# HELP stackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization CPU utilization.
# TYPE stackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization gauge
stackdriver_gce_instance_compute_googleapis_com_instance_cpu_utilization{instance_name="web-1",project_id="prod-a",zone="europe-west1-b",unit="10^2.%",metadata_system_machine_type="e2-small"} 0.25 ` + itoaMillis(now.Add(-5*time.Minute)) + "\n"
	if string(resp.Body) != want {
		t.Errorf("got\n%s\nwant\n%s", resp.Body, want)
	}
	api2 := distributionAPI(t)
	h := gcpCollector(t, api2, func(c *model.Collector, r *GCPMonitoringConfig) {
		c.Name, c.Request.Format, r.Metrics = "histogram", formatStackdriver, []Metric{{Prefix: "loadbalancing.googleapis.com/"}}
	})
	resp, err = scrape(t, h, "prod-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"# Cloud Monitoring's loadbalancing.googleapis.com/https/total_latencies of https_lb_rule, written stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_bucket, stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_sum and stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_count",
		"# TYPE stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies histogram",
		`stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_bucket{project_id="prod-a",unit="ms",le="10"} 3`,
		`stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_bucket{project_id="prod-a",unit="ms",le="+Inf"} 10`,
		`stackdriver_https_lb_rule_loadbalancing_googleapis_com_https_total_latencies_sum{project_id="prod-a",unit="ms"} 125`,
	} {
		if !strings.Contains(string(resp.Body), line+"\n") {
			t.Errorf("no %s in\n%s", line, resp.Body)
		}
	}
}

func itoaMillis(t time.Time) string { return strconv.FormatInt(t.UnixMilli(), 10) }

// A STRING series is no sample: it is left out and counted.
func TestAStringSeriesIsDroppedAndCounted(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Series[0].JSON["points"] = []any{map[string]any{"interval": map[string]any{"endTime": at(5 * time.Minute)}, "value": map[string]any{"stringValue": "RUNNING"}}}
	})
	doc := scrapeDoc(t, gcpCollector(t, api, nil), "prod-a", nil)
	if len(doc.Series) != 0 || doc.Dropped != 1 || collectorCount("gcp", "http_exporter_gcpmonitoring_dropped_series_total") != 1 {
		t.Errorf("series %+v, dropped %d", doc.Series, doc.Dropped)
	}
}

// With an aggregation, a read asks it, its window aligned to the alignment
// period.
func TestAnAggregatedReadIsAligned(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	scrapeNow = func() time.Time { return now.Add(30 * time.Second) }
	scrapeDoc(t, gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.IngestDelay = "0s"
		r.Metrics = []Metric{{Type: "compute.googleapis.com/instance/cpu/utilization", Aggregation: &Aggregation{
			AlignmentPeriod: model.Duration(time.Minute), Aligner: "ALIGN_MEAN", Reducer: "REDUCE_SUM", GroupBy: []string{"resource.labels.zone"},
		}}}
	}), "prod-a", nil)
	calls := api.Calls()
	q := calls[len(calls)-1].Query
	if q.Get("interval.endTime") != at(0) || q.Get("interval.startTime") != at(5*time.Minute) || q.Get("aggregation.alignmentPeriod") != "60s" ||
		q.Get("aggregation.perSeriesAligner") != "ALIGN_MEAN" || q.Get("aggregation.crossSeriesReducer") != "REDUCE_SUM" || q.Get("aggregation.groupByFields") != "resource.labels.zone" {
		t.Errorf("query %v", q)
	}
}

// A scrape reads concurrency types at once, no more.
func TestAScrapeReadsConcurrencyTypesAtOnce(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) { a.Delay = 50 * time.Millisecond })
	scrapeDoc(t, gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.Concurrency = 1 }), "prod-a", nil)
	if api.MaxInFlight != 1 {
		t.Errorf("%d reads at once, want 1", api.MaxInFlight)
	}
	api.Edit(func(a *gcpmonitoringtest.API) { a.MaxInFlight = 0 })
	scrapeDoc(t, gcpCollector(t, api, func(c *model.Collector, _ *GCPMonitoringConfig) { c.Name = "four" }), "prod-a", nil)
	if api.MaxInFlight != 2 {
		t.Errorf("%d reads at once, want both types", api.MaxInFlight)
	}
}

// A collector's keys are checked when it loads, each mistake named.
func TestARequestIsCheckedWhenItLoads(t *testing.T) {
	for _, tc := range []struct {
		edit func(*model.Collector, *GCPMonitoringConfig)
		want string
	}{
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Metrics = nil }, "metrics is required"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Metrics = []Metric{{}} }, "needs one of prefix"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Metrics = []Metric{{Type: "nope"}} }, "is no metric type"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) {
			r.Metrics = []Metric{{Type: "compute.googleapis.com/../x"}}
		}, "is no metric type"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Metrics = []Metric{{Prefix: "../"}} }, "no start of a metric type"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Scope = "all" }, "scope is \"all\""},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Scope, r.Via = scopeScope, "x-monitoring" }, "via names the scoping project"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Via = "Not A Project" }, "is no project"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Lookback = model.Duration(-time.Second) }, "negative lookback"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.IngestDelay = "soon" }, "ingest_delay is \"soon\""},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.MetadataLabels = []string{"zone"} }, "is no label of a series' metadata"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) { r.Timestamps = true }, "timestamps is for format stackdriver_exporter"},
		{func(c *model.Collector, r *GCPMonitoringConfig) {
			c.Request.Format, c.Decoder.Type = formatStackdriver, "json"
		}, "answers Prometheus text"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) {
			r.Metrics[0].Aggregation = &Aggregation{Reducer: "REDUCE_SUM"}
		}, "aggregation needs an aligner"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) {
			r.Metrics[0].Aggregation = &Aggregation{Aligner: "ALIGN_NONE", Reducer: "REDUCE_SUM"}
		}, "needs an aligner other than ALIGN_NONE"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) {
			r.Metrics[0].Aggregation = &Aggregation{Aligner: "ALIGN_MEAN", AlignmentPeriod: model.Duration(10 * time.Minute)}
		}, "longer than request.lookback"},
		{func(_ *model.Collector, r *GCPMonitoringConfig) {
			r.Metrics[0].Aggregation = &Aggregation{Aligner: "ALIGN_MEAN", AlignmentPeriod: model.Duration(time.Minute), GroupBy: []string{"zone"}}
		}, "group_by needs a reducer"},
	} {
		c := &model.Collector{Name: "gcp", Request: model.RequestConfig{Type: fetch.RequestTypeGCPMonitoring}}
		own := GCPMonitoringConfig{Metrics: []Metric{{Prefix: "compute.googleapis.com/"}}}
		tc.edit(c, &own)
		c.Request.Own = own
		if err := fetch.ValidateRequest(c); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("err=%v, want %q", err, tc.want)
		}
	}
}

// A target is a project, by its name or its ID alone, a folder or an
// organization; scope own reads a project alone, and a folder or an
// organization needs user_project, whose types are listed.
func TestATargetIsAProjectFolderOrOrganization(t *testing.T) {
	own := &model.Collector{Request: model.RequestConfig{Own: GCPMonitoringConfig{Scope: scopeOwn}}}
	scope := &model.Collector{Request: model.RequestConfig{Own: GCPMonitoringConfig{Scope: scopeScope, UserProject: "central"}}}
	if err := (gcpRequester{}).CheckTarget(&model.Collector{Request: model.RequestConfig{Own: GCPMonitoringConfig{Scope: scopeScope}}}, "folders/123", true); err == nil || !strings.Contains(err.Error(), "user_project") {
		t.Errorf("a folder without user_project: %v", err)
	}
	for target, ok := range map[string]bool{"projects/prod-a": true, "prod-a": true, "123456789": true, "example.com:legacy-1": true, "folders/123": false, "Prod": false, "projects/a b": false} {
		if err := (gcpRequester{}).CheckTarget(own, target, true); (err == nil) != ok {
			t.Errorf("%s: %v", target, err)
		}
	}
	for _, target := range []string{"folders/123", "organizations/456"} {
		if err := (gcpRequester{}).CheckTarget(scope, target, true); err != nil {
			t.Errorf("%s: %v", target, err)
		}
	}
}

// A failed call is an apiError naming the status and what Google said.
func TestGoogleSaid(t *testing.T) {
	err := error(&apiError{status: 403, said: fetch.GoogleSaid([]byte(`{"error":{"status":"PERMISSION_DENIED","message":"no\naccess"}}`))})
	if !errors.As(err, new(*apiError)) || err.Error() != "Cloud Monitoring answered 403: PERMISSION_DENIED no?access" {
		t.Errorf("%v", err)
	}
}

// The status page's section is there only with a gcpmonitoring collector in
// force. It counts each project billed's calls, 429s and series over
// the last minute and hour, with the series billed and their cost of a
// month at the last hour's rate at the list price; the rate limits the
// calls are held to, with this instance's share; each target's last scrape; and each
// listing kept, with a refresh that failed.
func TestTheStatusSection(t *testing.T) {
	freshState(t)
	statusNow = func() time.Time { return now }
	t.Cleanup(func() { statusNow = time.Now })
	api := computeAPI(t)
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.UserProject = "central" })
	if section := statusSection([]model.Collector{{Name: "web", Request: model.RequestConfig{Type: fetch.RequestTypeHTTP}}}, now); section != nil {
		t.Fatalf("a section without a gcpmonitoring collector: %+v", section)
	}
	scrapeDoc(t, c, "prod-a", nil)
	listingsNow = func() time.Time { return now.Add(2 * time.Hour) }
	api.Edit(func(a *gcpmonitoringtest.API) { a.RefuseList["compute.googleapis.com/"] = http.StatusTooManyRequests })
	if doc := scrapeDoc(t, c, "prod-a", nil); len(doc.Errors) != 1 {
		t.Fatalf("errors %v, want the listing kept in force", doc.Errors)
	}
	host := strings.TrimPrefix(api.URL, "http://")
	host = host[:strings.LastIndex(host, ":")]
	fetch.FollowHostRateLimits([]model.HostRateLimit{{Name: "cloud_monitoring", Hosts: []string{host}, Share: fetch.RateLimitShareCluster, RateLimit: model.RateLimitConfig{RequestsPerSecond: 10, Burst: intPointer(10)}}})
	fetch.SetRateShare(0.5)
	t.Cleanup(func() { fetch.FollowHostRateLimits(nil); fetch.SetRateShare(1) })
	section := statusSection([]model.Collector{*c}, now)
	if section == nil || len(section.Tables) != 4 {
		t.Fatalf("section %+v", section)
	}
	text := func(rows [][]fetch.StatusCell) [][]string {
		var out [][]string
		for _, row := range rows {
			var cells []string
			for _, cell := range row {
				cells = append(cells, cell.Text)
			}
			out = append(out, cells)
		}
		return out
	}
	projects := text(section.Tables[0].Rows)
	// Three calls of each scrape, a listing of the second refused; two
	// series returned, but four reads billed, one of each returning none:
	// four series an hour are 2,880 a month.
	if want := [][]string{{"projects/central", "6", "6", "1", "2", "2880", "$0.00"}}; !slices.EqualFunc(projects, want, slices.Equal) {
		t.Errorf("projects %v, want %v", projects, want)
	}
	// The entry's whole rate, the half this instance takes, and the five
	// calls at once that gives, none used since the entry came in force.
	if limits := text(section.Tables[1].Rows); !slices.EqualFunc(limits, [][]string{{"cloud_monitoring", "10", "50.0%", "5", "5", "0, 0"}}, slices.Equal) {
		t.Errorf("rate limits %v", limits)
	}
	targets := text(section.Tables[2].Rows)
	if len(targets) != 1 || targets[0][0] != "gcp" || targets[0][1] != "projects/prod-a" || targets[0][3] != "2 of 2" || targets[0][4] != "3" {
		t.Errorf("targets %v", targets)
	}
	listing := section.Tables[3].Rows
	if len(listing) != 1 || listing[0][1].Text != "compute.googleapis.com/" || listing[0][2].Text != "2" || !listing[0][5].Bad || !strings.Contains(listing[0][5].Text, "429") {
		t.Errorf("listings %+v", listing)
	}
}

// Two series whose labels, normalized, are one series' to Prometheus, as a
// resource label left out for a metric label's name gives, are written
// once, so the scrape's check does not refuse the whole answer.
func TestSeriesOneToPrometheusAreWrittenOnce(t *testing.T) {
	two := []series{
		{Type: "x.googleapis.com/a", Kind: "GAUGE", ResourceType: "r", MetricLabels: map[string]string{"zone": "a"}, ResourceLabels: map[string]string{"zone": "b"}, Value: 1},
		{Type: "x.googleapis.com/a", Kind: "GAUGE", ResourceType: "r", MetricLabels: map[string]string{"zone": "a"}, ResourceLabels: map[string]string{"zone": "c"}, Value: 2},
		{Type: "x.googleapis.com/a", Kind: "GAUGE", ResourceType: "r", MetricLabels: map[string]string{"zone": "a", "empty": ""}, Value: 3},
	}
	text := string(exposition(two, true, false))
	if n := strings.Count(text, "stackdriver_r_x_googleapis_com_a{"); n != 1 {
		t.Errorf("%d samples, want one:\n%s", n, text)
	}
}

// The counters of a target no scrape has taken for delta_ttl go, and so
// does its row of the status page after a day, so a target that discovery
// no longer finds keeps nothing.
func TestAGoneTargetKeepsNothing(t *testing.T) {
	freshState(t)
	deltaStoreOf("gcp", "projects/gone", time.Minute)
	scrapeNow = func() time.Time { return now.Add(2 * time.Minute) }
	deltaStoreOf("gcp", "projects/here", time.Minute)
	deltaStores.mu.Lock()
	_, kept := deltaStores.stores[[2]string{"gcp", "projects/gone"}]
	deltaStores.mu.Unlock()
	if kept {
		t.Error("the counters of a target unscraped past delta_ttl are kept")
	}
	statusNow = func() time.Time { return now }
	t.Cleanup(func() { statusNow = time.Now })
	recordTarget(targetKey{"gcp", "projects/gone", ""}, &document{}, "projects/gone", "projects/gone")
	statusNow = func() time.Time { return now.Add(25 * time.Hour) }
	recordTarget(targetKey{"gcp", "projects/here", ""}, &document{}, "projects/here", "projects/here")
	status.mu.Lock()
	_, kept = status.targets[targetKey{"gcp", "projects/gone", ""}]
	status.mu.Unlock()
	if kept {
		t.Error("the row of a target unscraped for a day is kept")
	}
}

func intPointer(n int) *int { return &n }

// A call is counted on the status page where the self-metrics count it,
// as it is made, so a call that gets no answer is counted by both.
func TestTheStatusPageCountsTheCallsTheSelfMetricsCount(t *testing.T) {
	freshState(t)
	statusNow = func() time.Time { return now }
	t.Cleanup(func() { statusNow = time.Now })
	api := computeAPI(t)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.APIURL = gone.URL })
	if _, err := scrape(t, c, "prod-a", nil); err == nil {
		t.Fatal("a scrape of an API that does not answer succeeded")
	}
	calls := collectorCount("gcp", "http_exporter_gcpmonitoring_calls_total")
	rows := projectsTable(now).Rows
	if calls == 0 || len(rows) != 1 || rows[0][2].Text != strconv.FormatFloat(calls, 'f', 0, 64) {
		t.Errorf("self-metrics count %v calls, the status page %v", calls, rows)
	}
}

// A type sampled less often than lookback is read over a sample period, so
// its point is in the window; and the document says each type's kind,
// unit, sample period, ingest delay and window.
func TestASlowTypeIsReadOverItsSamplePeriod(t *testing.T) {
	freshState(t)
	api := gcpmonitoringtest.Start(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Descriptors["prod-a"] = []gcpmonitoringtest.Descriptor{
			{Type: "storage.googleapis.com/storage/total_bytes", Kind: "GAUGE", ValueType: "DOUBLE", Unit: "By", SamplePeriod: "300s", IngestDelay: "600s", Active: true},
		}
		a.Series = []gcpmonitoringtest.Series{
			gcpmonitoringtest.Gauge("prod-a", "storage.googleapis.com/storage/total_bytes", "gcs_bucket", nil, 42, at(14*time.Minute)),
		}
	})
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics, r.Lookback = []Metric{{Prefix: "storage.googleapis.com/"}}, model.Duration(time.Minute)
	})
	doc := scrapeDoc(t, c, "prod-a", nil)
	if len(doc.Series) != 1 {
		t.Errorf("series %+v, want the point 14m ago in a window of 5m ending 10m ago", doc.Series)
	}
	r := doc.Types[0]
	if r.Kind != "GAUGE" || r.Unit != "By" || r.SamplePeriod != "300s" || r.IngestDelay != "600s" || !r.End.Equal(now.Add(-10*time.Minute)) || !r.Start.Equal(now.Add(-15*time.Minute)) {
		t.Errorf("type %+v", r)
	}
}

// A folder is read with one call per type for every project under it, its
// types listed in user_project, since Cloud Monitoring lists a project's
// types alone.
func TestAFolderListsItsTypesInUserProject(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	api.Edit(func(a *gcpmonitoringtest.API) {
		a.Descriptors["central"] = a.Descriptors["prod-a"]
		a.Scopes["folders/123"] = []string{"prod-a"}
	})
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) { r.Scope, r.UserProject = scopeScope, "central" })
	doc := scrapeDoc(t, c, "folders/123", nil)
	if len(doc.Errors) > 0 || len(doc.Series) != 1 || doc.Series[0].ProjectID != "prod-a" {
		t.Fatalf("series %+v, errors %v", doc.Series, doc.Errors)
	}
	for _, call := range api.Calls() {
		if strings.HasSuffix(call.Path, "/metricDescriptors") && call.Path != "/v3/projects/central/metricDescriptors" {
			t.Errorf("listed in %s, want central", call.Path)
		}
	}
}

// A project no call has been billed to for an hour goes when another is
// billed for the first time, so projects that come and go keep nothing.
func TestAProjectNoLongerBilledGoes(t *testing.T) {
	freshState(t)
	statusNow = func() time.Time { return now }
	t.Cleanup(func() { statusNow = time.Now })
	countCall("projects/gone")
	statusNow = func() time.Time { return now.Add(2 * time.Hour) }
	countCall("projects/here")
	status.mu.Lock()
	_, kept := status.charged["projects/gone"]
	status.mu.Unlock()
	if kept {
		t.Error("a project unbilled for an hour is kept")
	}
}

// Two targets of one scoping project that read different prefixes, as the
// regional layout's, are rows of their own on the status page.
func TestTargetsOfOneProjectAndTwoPrefixesAreRowsOfTheirOwn(t *testing.T) {
	freshState(t)
	api := computeAPI(t)
	c := gcpCollector(t, api, func(_ *model.Collector, r *GCPMonitoringConfig) {
		r.Metrics = []Metric{{Prefix: "{{param_prefix}}"}}
	})
	scrapeDoc(t, c, "prod-a", map[string]string{"param_prefix": "compute.googleapis.com/instance/cpu/"})
	scrapeDoc(t, c, "prod-a", map[string]string{"param_prefix": "compute.googleapis.com/instance/disk/"})
	rows := targetsTable(map[string]bool{"gcp": true}, now).Rows
	if len(rows) != 2 || rows[0][1].Note != "compute.googleapis.com/instance/cpu/" || rows[1][1].Note != "compute.googleapis.com/instance/disk/" {
		t.Errorf("rows %+v, want one for each prefix", rows)
	}
}

// A static target read less often than its collector keeps DELTA counters
// unseen is refused: each scrape would start them again from zero.
func TestATargetReadLessOftenThanDeltaTTLIsRefused(t *testing.T) {
	freshState(t)
	c := gcpCollector(t, computeAPI(t), nil)
	slow := &model.StaticTarget{Name: "storage", Interval: model.Duration(time.Hour)}
	if err := checkTargetRequest(c, slow); err == nil || !strings.Contains(err.Error(), "delta_ttl") {
		t.Errorf("err=%v, want the interval refused", err)
	}
	if err := checkTargetRequest(c, &model.StaticTarget{Name: "cpu", Interval: model.Duration(5 * time.Minute)}); err != nil {
		t.Error(err)
	}
	gauge := gcpCollector(t, computeAPI(t), func(_ *model.Collector, r *GCPMonitoringConfig) { r.Deltas = deltasGauge })
	if err := checkTargetRequest(gauge, slow); err != nil {
		t.Errorf("deltas gauge keeps no counter: %v", err)
	}
}
