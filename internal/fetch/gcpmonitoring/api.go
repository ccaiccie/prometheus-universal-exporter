package gcpmonitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// processMaxCalls bounds the calls in flight in the process, across every
// collector and target, so many scrapes at once cannot hold more pages in
// memory than it allows.
const processMaxCalls = 32

var processCalls = make(chan struct{}, processMaxCalls)

// caller makes the calls of one scrape: each an HTTP request made as http
// makes one, carrying the token and the user project.
type caller struct {
	c         *model.Collector
	overrides fetch.RequestOverrides
	endpoint  string
	tokens    *fetch.GCPTokens
	user      string
	// charged is the project a call is billed to: user, or the project
	// the calls name.
	charged string
	counts  *collectorCounts
	calls   atomic.Int64
}

// apiError is an answer of the API that was not 200: its status and what
// Google said.
type apiError struct {
	status int
	said   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("Cloud Monitoring answered %d: %s", e.status, e.said)
}

// get makes a GET to path (after /v3/) with query, and reads its answer
// into into. A token Google refused with 401 is dropped and asked again
// once.
func (k *caller) get(ctx context.Context, path string, query url.Values, into any) error {
	select {
	case processCalls <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-processCalls }()
	u, err := url.Parse(k.endpoint + "/v3/" + path)
	if err != nil {
		return err
	}
	u.RawQuery = query.Encode()
	for attempt := 0; ; attempt++ {
		token, kept, err := k.tokens.Token(ctx)
		if err != nil {
			return err
		}
		overrides := k.overrides.AtURL(u)
		overrides.Authorization = "Bearer " + token
		if k.user != "" {
			overrides.TypeHeaders = map[string]string{"X-Goog-User-Project": k.user}
		}
		// The self-metrics and the status page count a call where it is
		// made, so they agree, and a refusal where it is answered.
		k.calls.Add(1)
		k.counts.calls.Add(1)
		countCall(k.charged)
		resp, err := fetch.FetchOverHTTP(ctx, k.endpoint, k.c, overrides)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			k.counts.refused.Add(1)
			if resp.StatusCode == http.StatusTooManyRequests {
				countTooMany(k.charged)
			}
		}
		if resp.StatusCode == http.StatusUnauthorized && kept && attempt == 0 {
			k.tokens.Forget()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return &apiError{status: resp.StatusCode, said: googleSaid(resp.Body)}
		}
		if err := json.Unmarshal(resp.Body, into); err != nil {
			return fmt.Errorf("the answer to %s is not Cloud Monitoring's JSON: %w", path, err)
		}
		return nil
	}
}

// googleSaid is the message of a Google API error, or the start of the
// answer, on one line.
func googleSaid(body []byte) string {
	var answer struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &answer) == nil && answer.Error.Message != "" {
		return fetch.BrokerSaid(strings.TrimSpace(answer.Error.Status + " " + answer.Error.Message))
	}
	text := string(body)
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	return fetch.BrokerSaid(strings.Join(strings.Fields(text), " "))
}

// descriptor is what a scrape keeps of a metric type's descriptor.
type descriptor struct {
	Type        string `json:"type"`
	MetricKind  string `json:"metricKind"`
	ValueType   string `json:"valueType"`
	Unit        string `json:"unit"`
	Description string `json:"description"`
	Metadata    struct {
		SamplePeriod string `json:"samplePeriod"`
		IngestDelay  string `json:"ingestDelay"`
	} `json:"metadata"`
}

// ingestDelay is the descriptor's ingest delay, 0 when it gives none.
func (d *descriptor) ingestDelay() time.Duration {
	delay, _ := parseGoogleDuration(d.Metadata.IngestDelay)
	return delay
}

// parseGoogleDuration reads a protobuf Duration as JSON writes it, such as
// "240s" or "0.5s".
func parseGoogleDuration(s string) (time.Duration, error) {
	seconds, found := strings.CutSuffix(s, "s")
	if !found {
		return 0, fmt.Errorf("%q is no duration", s)
	}
	f, err := strconv.ParseFloat(seconds, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("%q is no duration", s)
	}
	return time.Duration(f * float64(time.Second)), nil
}

// listing is the types a prefix listed, as kept.
type listing struct {
	types   []descriptor
	listed  time.Time
	expires time.Time
	// failed and err are the last refresh that failed, which left the
	// types listed before in force.
	failed time.Time
	err    string
}

// listingKey is what a listing is kept by: the key file the token comes
// from, the endpoint, the project listed, the prefix and active_only. Two
// collectors, or two targets, with the same key share one listing.
type listingKey struct {
	credentials, endpoint, name, prefix string
	activeOnly                          bool
}

// listings are the kept listings, with a lock for each key, so the
// targets of one prefix wait for one listing rather than each make it.
var listings = struct {
	mu    sync.Mutex
	kept  map[listingKey]*listing
	locks map[listingKey]*sync.Mutex
}{kept: map[listingKey]*listing{}, locks: map[listingKey]*sync.Mutex{}}

// maxListings bounds the listings kept; past it, the expired ones go.
const maxListings = 10_000

// listingsNow is the clock of the listings; a test sets it.
var listingsNow = time.Now

// listPrefix is the types under prefix that name lists, from the kept
// listing while it lasts.
func (k *caller) listPrefix(ctx context.Context, name, prefix string, activeOnly bool, ttl time.Duration) (*listing, error) {
	key := listingKey{gcpRequest(k.c).CredentialsFile, k.endpoint, name, prefix, activeOnly}
	return keptListing(key, ttl, func() ([]descriptor, error) { return k.listTypes(ctx, name, prefix, activeOnly) })
}

// keptListing is the listing kept by key while it lasts, or the one list
// makes. A listing is made again when it expires; one that fails on any
// page is dropped whole, and the one before kept in force, with its
// failure, so a partial listing is never kept. The callers of one key
// wait for one listing rather than each make it.
func keptListing(key listingKey, ttl time.Duration, list func() ([]descriptor, error)) (*listing, error) {
	listings.mu.Lock()
	lock := listings.locks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		listings.locks[key] = lock
	}
	listings.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	listings.mu.Lock()
	kept := listings.kept[key]
	listings.mu.Unlock()
	now := listingsNow()
	if kept != nil && now.Before(kept.expires) {
		return kept, nil
	}
	types, err := list()
	listings.mu.Lock()
	defer listings.mu.Unlock()
	if err != nil {
		if kept == nil {
			return nil, err
		}
		// The listing before stays in force; it is tried again at the next
		// scrape.
		failed := *kept
		failed.failed, failed.err = now, err.Error()
		listings.kept[key] = &failed
		return &failed, nil
	}
	fresh := &listing{types: types, listed: now, expires: now.Add(ttl)}
	listings.kept[key] = fresh
	if len(listings.kept) > maxListings {
		for other, l := range listings.kept {
			if !now.Before(l.expires) {
				delete(listings.kept, other)
				delete(listings.locks, other)
			}
		}
	}
	return fresh, nil
}

// listTypes lists the types under prefix, every page of them.
func (k *caller) listTypes(ctx context.Context, name, prefix string, activeOnly bool) ([]descriptor, error) {
	var types []descriptor
	token := ""
	for {
		query := url.Values{"filter": {fmt.Sprintf("metric.type = starts_with(%q)", prefix)}}
		if activeOnly {
			query.Set("activeOnly", "true")
		}
		if token != "" {
			query.Set("pageToken", token)
		}
		var page struct {
			MetricDescriptors []descriptor `json:"metricDescriptors"`
			NextPageToken     string       `json:"nextPageToken"`
		}
		if err := k.get(ctx, name+"/metricDescriptors", query, &page); err != nil {
			return nil, fmt.Errorf("listing the types under %s: %w", prefix, err)
		}
		types = append(types, page.MetricDescriptors...)
		if page.NextPageToken == "" {
			return types, nil
		}
		token = page.NextPageToken
	}
}

// describe is the descriptor of one type, kept as a listing of it is.
func (k *caller) describe(ctx context.Context, name, metricType string, ttl time.Duration) (*listing, error) {
	key := listingKey{gcpRequest(k.c).CredentialsFile, k.endpoint, name, "=" + metricType, false}
	return keptListing(key, ttl, func() ([]descriptor, error) {
		var d descriptor
		if err := k.get(ctx, name+"/metricDescriptors/"+metricType, nil, &d); err != nil {
			return nil, fmt.Errorf("reading the descriptor of %s: %w", metricType, err)
		}
		return []descriptor{d}, nil
	})
}

// timeSeries is a series of timeSeries.list's answer with view FULL.
type timeSeries struct {
	Metric struct {
		Type   string            `json:"type"`
		Labels map[string]string `json:"labels"`
	} `json:"metric"`
	Resource struct {
		Type   string            `json:"type"`
		Labels map[string]string `json:"labels"`
	} `json:"resource"`
	Metadata struct {
		SystemLabels map[string]any    `json:"systemLabels"`
		UserLabels   map[string]string `json:"userLabels"`
	} `json:"metadata"`
	MetricKind string  `json:"metricKind"`
	ValueType  string  `json:"valueType"`
	Unit       string  `json:"unit"`
	Points     []point `json:"points"`
}

type point struct {
	Interval struct {
		StartTime string `json:"startTime"`
		EndTime   string `json:"endTime"`
	} `json:"interval"`
	Value struct {
		BoolValue         *bool         `json:"boolValue"`
		Int64Value        *string       `json:"int64Value"`
		DoubleValue       *float64      `json:"doubleValue"`
		StringValue       *string       `json:"stringValue"`
		DistributionValue *distribution `json:"distributionValue"`
	} `json:"value"`
}

type distribution struct {
	Count         string  `json:"count"`
	Mean          float64 `json:"mean"`
	BucketOptions struct {
		LinearBuckets *struct {
			NumFiniteBuckets int     `json:"numFiniteBuckets"`
			Width            float64 `json:"width"`
			Offset           float64 `json:"offset"`
		} `json:"linearBuckets"`
		ExponentialBuckets *struct {
			NumFiniteBuckets int     `json:"numFiniteBuckets"`
			GrowthFactor     float64 `json:"growthFactor"`
			Scale            float64 `json:"scale"`
		} `json:"exponentialBuckets"`
		ExplicitBuckets *struct {
			Bounds []float64 `json:"bounds"`
		} `json:"explicitBuckets"`
	} `json:"bucketOptions"`
	BucketCounts []string `json:"bucketCounts"`
}

// readRequest is one type's read: the name the call names, its filter, its
// window and its aggregation.
type readRequest struct {
	name, filter string
	start, end   time.Time
	aggregation  *Aggregation
	pageSize     int
}

// read reads every page of one type's series, handing each series to keep
// as its page comes, so a page is let go before the next is asked for. It
// returns how many series came back.
func (k *caller) read(ctx context.Context, r readRequest, keep func(*timeSeries)) (int, error) {
	token := ""
	returned := 0
	for {
		query := url.Values{
			"filter":             {r.filter},
			"interval.startTime": {r.start.UTC().Format(time.RFC3339)},
			"interval.endTime":   {r.end.UTC().Format(time.RFC3339)},
			"view":               {"FULL"},
			"pageSize":           {strconv.Itoa(r.pageSize)},
		}
		if a := r.aggregation; a != nil {
			if a.AlignmentPeriod > 0 {
				query.Set("aggregation.alignmentPeriod", strconv.FormatInt(int64(time.Duration(a.AlignmentPeriod)/time.Second), 10)+"s")
			}
			if a.Aligner != "" {
				query.Set("aggregation.perSeriesAligner", a.Aligner)
			}
			if a.Reducer != "" {
				query.Set("aggregation.crossSeriesReducer", a.Reducer)
			}
			for _, field := range a.GroupBy {
				query.Add("aggregation.groupByFields", field)
			}
		}
		if token != "" {
			query.Set("pageToken", token)
		}
		var page struct {
			TimeSeries      []timeSeries `json:"timeSeries"`
			NextPageToken   string       `json:"nextPageToken"`
			ExecutionErrors []struct {
				Message string `json:"message"`
			} `json:"executionErrors"`
		}
		if err := k.get(ctx, r.name+"/timeSeries", query, &page); err != nil {
			return returned, err
		}
		returned += len(page.TimeSeries)
		k.counts.series.Add(int64(len(page.TimeSeries)))
		countSeries(k.charged, int64(len(page.TimeSeries)))
		for i := range page.TimeSeries {
			keep(&page.TimeSeries[i])
		}
		if len(page.ExecutionErrors) > 0 {
			return returned, fmt.Errorf("the read is incomplete, as Cloud Monitoring says: %s", fetch.BrokerSaid(page.ExecutionErrors[0].Message))
		}
		if page.NextPageToken == "" {
			return returned, nil
		}
		token = page.NextPageToken
	}
}

// tooManyRequests says the API answered a call 429, which fails the whole
// scrape rather than one type's read: the calls after it would be too.
func tooManyRequests(err error) bool {
	var refused *apiError
	return errors.As(err, &refused) && refused.status == http.StatusTooManyRequests
}

// unauthenticated says Google refused the token, which fails the whole
// scrape.
func unauthenticated(err error) bool {
	var refused *apiError
	return errors.As(err, &refused) && refused.status == http.StatusUnauthorized
}
