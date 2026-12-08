package gcpmonitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// scrapeNow is the clock of a scrape's windows; a test sets it.
var scrapeNow = time.Now

// document is what a scrape found, as the transforms read it.
type document struct {
	// Target is the target's name, and Read the name the calls named: the
	// target's, or via's.
	Target string   `json:"target"`
	Read   string   `json:"read"`
	Series []series `json:"series"`
	// Types are the types read, each with how its read went.
	Types           []typeRead `json:"types"`
	Errors          []string   `json:"errors"`
	Calls           int64      `json:"calls"`
	SeriesReturned  int64      `json:"series_returned"`
	Duplicates      int64      `json:"duplicates"`
	Dropped         int64      `json:"dropped"`
	DurationSeconds float64    `json:"duration_seconds"`
}

// series is a time series as the answer keeps it: its newest point, or
// the sum of a DELTA's points.
type series struct {
	Type           string            `json:"type"`
	Kind           string            `json:"kind"`
	ValueType      string            `json:"value_type"`
	Unit           string            `json:"unit"`
	ResourceType   string            `json:"resource_type"`
	ProjectID      string            `json:"project_id"`
	MetricLabels   map[string]string `json:"metric_labels"`
	ResourceLabels map[string]string `json:"resource_labels"`
	MetadataLabels map[string]string `json:"metadata_labels"`
	// Value is the point's value; a distribution's is its count.
	Value        float64    `json:"value"`
	EndTime      time.Time  `json:"end_time"`
	Distribution *histogram `json:"distribution,omitempty"`
	key          string     // seriesKey
	help         string     // the descriptor's description
	// deltas are a DELTA series' points, oldest first, which deltas
	// counter sums.
	deltas []deltaPoint
}

// histogram is a distribution as Prometheus counts it: buckets by their
// upper bound, cumulative, the last +Inf.
type histogram struct {
	Count   float64  `json:"count"`
	Sum     float64  `json:"sum"`
	Buckets []bucket `json:"buckets"`
}

type bucket struct {
	LE    float64 `json:"le"`
	Count float64 `json:"count"`
}

// MarshalJSON writes the bound as Prometheus writes le, a string, so the
// last is "+Inf", which JSON has no number for.
func (b bucket) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		LE    string  `json:"le"`
		Count float64 `json:"count"`
	}{formatValue(b.LE), b.Count})
}

// UnmarshalJSON reads a bucket as MarshalJSON writes it.
func (b *bucket) UnmarshalJSON(data []byte) error {
	var written struct {
		LE    string  `json:"le"`
		Count float64 `json:"count"`
	}
	if err := json.Unmarshal(data, &written); err != nil {
		return err
	}
	le, err := strconv.ParseFloat(written.LE, 64)
	if err != nil {
		return err
	}
	b.LE, b.Count = le, written.Count
	return nil
}

// typeRead is how one type's read went, with what its descriptor says of
// it and the window read.
type typeRead struct {
	Type      string `json:"type"`
	Kind      string `json:"kind"`
	ValueType string `json:"value_type"`
	Unit      string `json:"unit"`
	// SamplePeriod and IngestDelay are the descriptor's, as Google writes
	// a duration, such as "60s"; empty when it gives none.
	SamplePeriod string    `json:"sample_period,omitempty"`
	IngestDelay  string    `json:"ingest_delay,omitempty"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	Series       int       `json:"series"`
	Seconds      float64   `json:"seconds"`
	Error        string    `json:"error,omitempty"`
}

// Fetch performs one scrape of a gcpmonitoring collector: the types to
// read, their reads, and the answer of what they returned.
func (gcpRequester) Fetch(ctx context.Context, target string, c *model.Collector, overrides fetch.RequestOverrides, _ http.Header) (*fetch.HTTPResponse, error) {
	start := time.Now()
	r := gcpRequest(c)
	name, err := resourceName(target)
	if err != nil {
		return nil, fmt.Errorf("%s %w", target, err)
	}
	rendered, via, user, err := render(r, overrides.Params)
	if err != nil {
		return nil, err
	}
	sc := &scrapeRun{r: r, name: name, read: name, project: strings.TrimPrefix(name, "projects/"), via: via != ""}
	for i, m := range rendered {
		if i > 0 {
			sc.reads += ", "
		}
		sc.reads += m.Prefix + m.Type
	}
	if via != "" {
		sc.read = "projects/" + strings.TrimPrefix(via, "projects/")
	}
	tokens, err := fetch.SharedGCPTokens(r.CredentialsFile, fetch.GCPMonitoringReadScope)
	if err != nil {
		return nil, err
	}
	sc.k = &caller{c: c, overrides: overrides, endpoint: r.APIURL, tokens: tokens, user: strings.TrimPrefix(user, "projects/"), charged: sc.read, counts: countsOf(c.Name)}
	if sc.k.user != "" {
		sc.k.charged = "projects/" + sc.k.user
	}
	// Cloud Monitoring lists and describes a project's types alone, so a
	// folder's or an organization's are user_project's.
	sc.types = sc.read
	if !strings.HasPrefix(sc.read, "projects/") {
		if sc.k.user == "" {
			return nil, fmt.Errorf("%s: a folder or an organization needs request.user_project, the project its metric types are listed in, which Cloud Monitoring lists for a project alone", name)
		}
		sc.types = sc.k.charged
	}
	sc.doc = &document{Target: name, Read: sc.read, Series: []series{}, Types: []typeRead{}, Errors: []string{}}
	plan, err := sc.plan(ctx, rendered)
	if err != nil {
		sc.failed(c.Name, err)
		return nil, err
	}
	kept, err := sc.readAll(ctx, plan)
	if err != nil {
		sc.failed(c.Name, err)
		return nil, err
	}
	doc := sc.doc
	store := deltaStoreOf(c.Name, name, time.Duration(r.DeltaTTL))
	for _, key := range model.SortedKeys(kept) {
		s := kept[key]
		if strings.HasPrefix(s.Kind, "DELTA") && r.Deltas == deltasCounter {
			store.add(s)
		}
		doc.Series = append(doc.Series, *s)
	}
	store.prune()
	doc.Calls = sc.k.calls.Load()
	for _, t := range doc.Types {
		doc.SeriesReturned += int64(t.Series)
	}
	counts := countsOf(c.Name)
	counts.duplicates.Add(doc.Duplicates)
	counts.dropped.Add(doc.Dropped)
	doc.DurationSeconds = time.Since(start).Seconds()
	recordTarget(sc.key(c.Name), doc, sc.k.charged, sc.read)
	return answer(doc, c.Request.Format, r)
}

// scrapeRun is one scrape's settings and what it has found so far.
type scrapeRun struct {
	r                   GCPMonitoringConfig
	name, read, project string
	// types is the project whose metric types are listed: read, or
	// user_project's for a folder or an organization.
	types string
	// reads are the entries' prefixes and types, filled, as the status
	// page names what a target reads.
	reads string
	via   bool
	k     *caller
	doc   *document
}

// failed keeps on the status page a scrape that failed as a whole, with
// its error, so a target whose scrapes fail, as on a 429, shows why rather
// than its last scrape that did not.
func (sc *scrapeRun) failed(collector string, err error) {
	sc.doc.Calls = sc.k.calls.Load()
	sc.doc.Errors = []string{err.Error()}
	recordTarget(sc.key(collector), sc.doc, sc.k.charged, sc.read)
}

// key is the scrape's row of the status page's targets table: the
// target, and the prefixes and types it reads.
func (sc *scrapeRun) key(collector string) targetKey {
	return targetKey{collector, sc.name, sc.reads}
}

// planned is a type to read, with the entry it comes of.
type planned struct {
	d      descriptor
	metric Metric
}

// plan is the types to read: each entry's type, or those its prefix
// lists, each once.
func (sc *scrapeRun) plan(ctx context.Context, rendered []Metric) ([]planned, error) {
	var plan []planned
	seen := map[string]bool{}
	ttl := time.Duration(sc.r.DescriptorTTL)
	for _, m := range rendered {
		var l *listing
		var err error
		if m.Prefix != "" {
			l, err = sc.k.listPrefix(ctx, sc.types, m.Prefix, *sc.r.ActiveOnly, ttl)
		} else {
			l, err = sc.k.describe(ctx, sc.types, m.Type, ttl)
		}
		if err != nil {
			if fatal(err) {
				return nil, fmt.Errorf("%s: %w", sc.name, err)
			}
			sc.doc.Errors = append(sc.doc.Errors, err.Error())
			continue
		}
		if l.err != "" {
			sc.doc.Errors = append(sc.doc.Errors, fmt.Sprintf("listing %s failed, and the listing of %s is used: %s", m.Prefix+m.Type, l.listed.UTC().Format(time.RFC3339), l.err))
		}
		for _, d := range l.types {
			if !seen[d.Type] { // an entry before reads it already
				seen[d.Type] = true
				plan = append(plan, planned{d, m})
			}
		}
	}
	if len(plan) == 0 && len(sc.doc.Errors) > 0 {
		return nil, fmt.Errorf("%s: nothing to read: %s", sc.name, strings.Join(sc.doc.Errors, "; "))
	}
	return plan, nil
}

// readAll reads each type of plan, concurrency of them at once, and keeps
// the newest point of each series. A failure of the whole scrape (fatal)
// stops the reads still to come, whose calls would fail as it did.
func (sc *scrapeRun) readAll(ctx context.Context, plan []planned) (map[string]*series, error) {
	r := sc.r
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	kept := map[string]*series{}
	var duplicates, dropped atomic.Int64
	var stopped error // the first fatal failure, which cancel follows
	reads := make([]typeRead, len(plan))
	failures := make([]error, len(plan))
	slots := make(chan struct{}, r.Concurrency)
	var wg sync.WaitGroup
	now := scrapeNow()
	for i, p := range plan {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			began := time.Now()
			req := readRequest{name: sc.read, filter: filterOf(p.d.Type, p.metric.Filter, r.Scope, sc.via, sc.name, sc.project), aggregation: p.metric.Aggregation, pageSize: r.PageSize}
			req.start, req.end = windowOf(now, r, p.d, p.metric.Aggregation)
			n, err := sc.k.read(ctx, req, func(ts *timeSeries) {
				s, ok := seriesOf(ts, &p.d, r.MetadataLabels)
				if !ok {
					dropped.Add(1)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				if other := kept[s.key]; other != nil {
					duplicates.Add(1)
					if !s.EndTime.After(other.EndTime) {
						return
					}
				}
				kept[s.key] = s
			})
			reads[i] = typeRead{
				Type: p.d.Type, Kind: p.d.MetricKind, ValueType: p.d.ValueType, Unit: p.d.Unit,
				SamplePeriod: p.d.Metadata.SamplePeriod, IngestDelay: p.d.Metadata.IngestDelay,
				Start: req.start, End: req.end, Series: n, Seconds: time.Since(began).Seconds(),
			}
			if err != nil {
				reads[i].Error = err.Error()
				failures[i] = err
				if fatal(err) {
					mu.Lock()
					if stopped == nil {
						stopped = fmt.Errorf("%s: reading %s: %w", sc.name, p.d.Type, err)
					}
					mu.Unlock()
					cancel()
				}
			}
		}()
	}
	wg.Wait()
	if stopped != nil {
		return nil, stopped
	}
	if err := ctx.Err(); err != nil { // the scrape's end came before a read
		return nil, fmt.Errorf("%s: %w", sc.name, err)
	}
	for i, err := range failures {
		if err == nil {
			continue
		}
		sc.doc.Errors = append(sc.doc.Errors, fmt.Sprintf("reading %s: %v", plan[i].d.Type, err))
	}
	if len(plan) > 0 && !slices.ContainsFunc(failures, func(err error) bool { return err == nil }) {
		return nil, fmt.Errorf("%s: every read failed, the first with: %w", sc.name, failures[0])
	}
	sc.doc.Types = reads
	sc.doc.Duplicates, sc.doc.Dropped = duplicates.Load(), dropped.Load()
	return kept, nil
}

// answer is the scrape's answer: the document as JSON, or its series in
// stackdriver_exporter's names.
func answer(doc *document, format string, r GCPMonitoringConfig) (*fetch.HTTPResponse, error) {
	resp := &fetch.HTTPResponse{StatusCode: http.StatusOK}
	if format == formatStackdriver {
		resp.Body = exposition(doc.Series, r.Deltas == deltasCounter, r.Timestamps)
		resp.Headers = http.Header{"Content-Type": {"text/plain; version=0.0.4; charset=utf-8"}}
		return resp, nil
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	resp.Body = body
	resp.Headers = http.Header{"Content-Type": {"application/json"}}
	return resp, nil
}

// fatal says a failure is of the whole scrape, not of one type: the
// token refused, a 429, or the deadline past.
func fatal(err error) bool {
	return unauthenticated(err) || tooManyRequests(err) || isDeadline(err)
}

func isDeadline(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || strings.Contains(err.Error(), context.DeadlineExceeded.Error())
}

// render fills the placeholders of the request's templated keys.
func render(r GCPMonitoringConfig, params map[string]string) (metrics []Metric, via, user string, err error) {
	fill := func(where, text string) string {
		if err != nil || !fetch.HasPathParams(text) {
			return text
		}
		var out string
		out, err = fetch.TemplateField{Where: where, Text: text, Kind: templateKind}.Render(params)
		return out
	}
	metrics = make([]Metric, len(r.Metrics))
	for i, m := range r.Metrics {
		m.Prefix = fill(fmt.Sprintf("request.metrics[%d].prefix", i), m.Prefix)
		m.Type = fill(fmt.Sprintf("request.metrics[%d].type", i), m.Type)
		m.Filter = fill(fmt.Sprintf("request.metrics[%d].filter", i), m.Filter)
		metrics[i] = m
	}
	via = fill("request.via", r.Via)
	user = fill("request.user_project", r.UserProject)
	if err != nil {
		return nil, "", "", err
	}
	// A filled value is held to what a written one is, so a parameter
	// cannot make a call name another path of the API.
	for i, m := range metrics {
		if m.Prefix == "" && m.Type == "" {
			return nil, "", "", fmt.Errorf("request.metrics[%d] is empty once its placeholders are filled; give the parameter a value", i)
		}
		if err := checkMetric(fmt.Sprintf("request.metrics[%d], its placeholders filled,", i), m, time.Duration(r.Lookback)); err != nil {
			return nil, "", "", err
		}
	}
	for _, key := range []struct{ name, value string }{{"via", via}, {"user_project", user}} {
		if key.value != "" && !projectPattern.MatchString(strings.TrimPrefix(key.value, "projects/")) {
			return nil, "", "", fmt.Errorf("request.%s is %q once its placeholders are filled, which is no project", key.name, key.value)
		}
	}
	return metrics, via, user, nil
}

// filterOf is the filter of a type's read: its type, the entry's filter,
// and, with scope own, the target project, which a scoping project's read
// would otherwise go beyond.
func filterOf(metricType, filter, scope string, via bool, name, project string) string {
	parts := []string{fmt.Sprintf("metric.type = %q", metricType)}
	if filter != "" {
		parts = append(parts, "("+filter+")")
	}
	if scope == scopeOwn && (via || strings.HasPrefix(name, "projects/")) {
		parts = append(parts, fmt.Sprintf("project = %q", project))
	}
	return strings.Join(parts, " AND ")
}

// windowOf is a type's read window: ending its ingest delay before now,
// lookback long, or the type's sample period when that is longer, aligned
// to the alignment period when there is one, so two instances, or two
// scrapes, ask the same window.
func windowOf(now time.Time, r GCPMonitoringConfig, d descriptor, a *Aggregation) (start, end time.Time) {
	delay := d.ingestDelay()
	if r.IngestDelay != ingestDelayAuto {
		delay, _ = time.ParseDuration(r.IngestDelay)
	}
	end = now.Add(-delay)
	// A type sampled less often than lookback would often have no point in
	// it: its window is a sample period long.
	period, _ := parseGoogleDuration(d.Metadata.SamplePeriod)
	start = end.Add(-max(time.Duration(r.Lookback), period))
	if a != nil && a.AlignmentPeriod > 0 {
		period := time.Duration(a.AlignmentPeriod)
		end = end.Truncate(period)
		start = start.Truncate(period)
	}
	return start, end
}

// seriesKey is a series' identity: its type and every label, each name
// and value apart, joined by a byte no UTF-8 text holds, so no label value
// can make two series one.
func seriesKey(s *series) string {
	var b strings.Builder
	b.WriteString(s.Type)
	b.WriteByte(0xff)
	b.WriteString(s.ResourceType)
	for _, labels := range []map[string]string{s.MetricLabels, s.ResourceLabels, s.MetadataLabels} {
		b.WriteByte(0xfe)
		for _, k := range model.SortedKeys(labels) {
			b.WriteByte(0xff)
			b.WriteString(k)
			b.WriteByte(0xff)
			b.WriteString(labels[k])
		}
	}
	return b.String()
}

// seriesOf is the series a read returned, as the answer keeps it, and
// false for one it leaves out: of a STRING or MONEY value, or without a
// point.
func seriesOf(ts *timeSeries, d *descriptor, metadata []string) (*series, bool) {
	if len(ts.Points) == 0 {
		return nil, false
	}
	kind, valueType := ts.MetricKind, ts.ValueType
	if kind == "" {
		kind = d.MetricKind
	}
	if valueType == "" {
		valueType = d.ValueType
	}
	unit := ts.Unit
	if unit == "" {
		unit = d.Unit
	}
	s := &series{
		Type: ts.Metric.Type, Kind: kind, ValueType: valueType, Unit: unit, ResourceType: ts.Resource.Type,
		ProjectID:    ts.Resource.Labels["project_id"],
		MetricLabels: nonNil(ts.Metric.Labels), ResourceLabels: nonNil(ts.Resource.Labels), MetadataLabels: map[string]string{},
		help: d.Description,
	}
	if s.Type == "" {
		s.Type = d.Type
	}
	for _, label := range metadata {
		group, key, _ := strings.Cut(label, ".")
		switch group {
		case "system":
			if v, ok := ts.Metadata.SystemLabels[key]; ok {
				s.MetadataLabels["system_"+key] = metadataText(v)
			}
		case "user":
			if v, ok := ts.Metadata.UserLabels[key]; ok {
				s.MetadataLabels["user_"+key] = v
			}
		}
	}
	// The newest point is the first; a DELTA's are all kept, newest first.
	end, value, h, ok := ts.Points[0].read()
	if !ok {
		return nil, false
	}
	s.EndTime, s.Value, s.Distribution = end, value, h
	if strings.HasPrefix(kind, "DELTA") {
		s.deltas = deltaPoints(ts.Points)
	}
	s.key = seriesKey(s)
	return s, true
}

// read is a point's end and value, a distribution's being its count and
// its histogram, and false for a point of a STRING or MONEY value, or one
// whose end or value cannot be read.
func (p *point) read() (end time.Time, value float64, h *histogram, ok bool) {
	end, err := time.Parse(time.RFC3339Nano, p.Interval.EndTime)
	if err != nil {
		return end, 0, nil, false
	}
	v := p.Value
	switch {
	case v.DoubleValue != nil:
		return end, *v.DoubleValue, nil, true
	case v.Int64Value != nil:
		n, err := strconv.ParseInt(*v.Int64Value, 10, 64)
		return end, float64(n), nil, err == nil
	case v.BoolValue != nil:
		if *v.BoolValue {
			return end, 1, nil, true
		}
		return end, 0, nil, true
	case v.DistributionValue != nil:
		h, ok := histogramOf(v.DistributionValue)
		if !ok {
			return end, 0, nil, false
		}
		return end, h.Count, h, true
	}
	return end, 0, nil, false // STRING, MONEY
}

// metadataText is a system label's value as text: a string as it is, a
// list of strings joined by commas, anything else as JSON.
func metadataText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			parts = append(parts, metadataText(item))
		}
		return strings.Join(parts, ",")
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func nonNil(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// histogramOf is a distribution's buckets as Prometheus counts them.
func histogramOf(d *distribution) (*histogram, bool) {
	count, err := strconv.ParseFloat(orZero(d.Count), 64)
	if err != nil {
		return nil, false
	}
	bounds := boundsOf(d)
	h := &histogram{Count: count, Sum: count * d.Mean}
	// bucketCounts[0] is the underflow bucket, below the first bound, and
	// the last the overflow; a list shorter than the buckets leaves the
	// rest at 0.
	var running float64
	for i := 0; i <= len(bounds); i++ {
		if i < len(d.BucketCounts) {
			n, err := strconv.ParseFloat(orZero(d.BucketCounts[i]), 64)
			if err != nil {
				return nil, false
			}
			running += n
		}
		le := math.Inf(1)
		if i < len(bounds) {
			le = bounds[i]
		}
		h.Buckets = append(h.Buckets, bucket{LE: le, Count: running})
	}
	h.Buckets[len(h.Buckets)-1].Count = count
	return h, true
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

// boundsOf is the upper bounds of a distribution's finite buckets: the
// underflow bucket's, then each finite bucket's.
func boundsOf(d *distribution) []float64 {
	o := d.BucketOptions
	switch {
	case o.LinearBuckets != nil:
		b := o.LinearBuckets
		out := make([]float64, 0, b.NumFiniteBuckets+1)
		for i := 0; i <= b.NumFiniteBuckets; i++ {
			out = append(out, b.Offset+b.Width*float64(i))
		}
		return out
	case o.ExponentialBuckets != nil:
		b := o.ExponentialBuckets
		out := make([]float64, 0, b.NumFiniteBuckets+1)
		for i := 0; i <= b.NumFiniteBuckets; i++ {
			out = append(out, b.Scale*math.Pow(b.GrowthFactor, float64(i)))
		}
		return out
	case o.ExplicitBuckets != nil:
		return slices.Clone(o.ExplicitBuckets.Bounds)
	}
	return nil
}
