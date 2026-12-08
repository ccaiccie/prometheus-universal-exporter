package gcpmonitoring

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The gcpmonitoring request type reads Google Cloud Monitoring's metrics
// over its REST API, as stackdriver_exporter does, but as a probe of a
// target: a project, a folder or an organization. So the Target Allocator
// spreads the projects over the exporter's instances, each target keeps
// its own point within its interval, and a scoping project is read with
// one call per metric type for every project its metrics scope monitors.
//
//	request:
//	  type: gcpmonitoring
//	  metrics:
//	    - prefix: compute.googleapis.com/instance/cpu/
//	    - type: loadbalancing.googleapis.com/https/request_count
//	      aggregation: {alignment_period: 60s, aligner: ALIGN_DELTA, reducer: REDUCE_SUM}
//	  scope: scope
//
// A scrape lists the metric types under each prefix
// (metricDescriptors.list, kept for descriptor_ttl and shared by every
// collector and target that lists the same prefix of the same project),
// then reads each type's time series over a window that ends its ingest
// delay ago (timeSeries.list), a few types at once, page after page. Each
// call is an HTTP request made as http makes one (FetchOverHTTP), so TLS,
// retries, proxies and rate limits are http's; it carries a token from the
// key file or the metadata server (fetch.GCPTokens), which needs no Google
// library.
//
// The answer keeps the newest point of each series: a JSON document of the
// series (document), or Prometheus text in stackdriver_exporter's names
// (format stackdriver_exporter, exposition.go). A DELTA point is summed
// into a counter across scrapes, and a DISTRIBUTION is a histogram.

// GCPMonitoringConfig is a gcpmonitoring collector's own request keys.
// What the answer is, request.format, is a key of the common part, which
// jmx takes too.
type GCPMonitoringConfig struct {
	// APIURL is the API's URL, https://monitoring.googleapis.com unless
	// set: a private endpoint, or a stand-in in tests.
	APIURL          string   `yaml:"api_url"`
	CredentialsFile string   `yaml:"credentials_file"`
	Metrics         []Metric `yaml:"metrics"`
	// Scope is own, the target project's series alone, or scope, every
	// project its metrics scope monitors.
	Scope string `yaml:"scope"`
	// Via is the scoping project a call names in place of the target, with
	// scope own; UserProject the project a call is billed to.
	Via         string `yaml:"via"`
	UserProject string `yaml:"user_project"`
	// ActiveOnly lists only the types with data in about the last 25
	// hours; true unless set false.
	ActiveOnly     *bool    `yaml:"active_only"`
	MetadataLabels []string `yaml:"metadata_labels"`
	// Lookback is how far back a read looks.
	Lookback model.Duration `yaml:"lookback"`
	// IngestDelay is auto, each type's own, or a duration for every type.
	IngestDelay   string         `yaml:"ingest_delay"`
	Deltas        string         `yaml:"deltas"`
	DeltaTTL      model.Duration `yaml:"delta_ttl"`
	DescriptorTTL model.Duration `yaml:"descriptor_ttl"`
	Concurrency   int            `yaml:"concurrency"`
	PageSize      int            `yaml:"page_size"`
	Timestamps    bool           `yaml:"timestamps"`
}

// Metric is an entry of request.metrics: every type under a prefix, or one
// type, with a filter ANDed with it and an aggregation.
type Metric struct {
	Prefix      string       `yaml:"prefix"`
	Type        string       `yaml:"type"`
	Filter      string       `yaml:"filter"`
	Aggregation *Aggregation `yaml:"aggregation"`
}

// Aggregation is a read's aggregation, as the API names its parts.
type Aggregation struct {
	AlignmentPeriod model.Duration `yaml:"alignment_period"`
	Aligner         string         `yaml:"aligner"`
	Reducer         string         `yaml:"reducer"`
	GroupBy         []string       `yaml:"group_by"`
}

// gcpRequest is a gcpmonitoring collector's own keys.
func gcpRequest(c *model.Collector) GCPMonitoringConfig {
	own, _ := c.Request.Own.(GCPMonitoringConfig)
	return own
}

const (
	defaultEndpoint      = "https://monitoring.googleapis.com"
	scopeOwn             = "own"
	scopeScope           = "scope"
	deltasCounter        = "counter"
	deltasGauge          = "gauge"
	formatDocument       = "document"
	formatStackdriver    = "stackdriver_exporter"
	ingestDelayAuto      = "auto"
	defaultLookback      = 5 * time.Minute
	defaultDeltaTTL      = 30 * time.Minute
	defaultDescriptorTTL = time.Hour
	defaultConcurrency   = 4
	maxConcurrency       = 32
	defaultPageSize      = 10_000
	maxPageSize          = 100_000
	maxMetrics           = 100
	maxMetadataLabels    = 20
	// templateKind is the kind of the type's templated keys
	// (fetch.TemplateField), whose values are held to gcpValue.
	templateKind = "gcpmonitoring"
)

var (
	scopes  = []string{scopeOwn, scopeScope}
	deltas  = []string{deltasCounter, deltasGauge}
	formats = []string{formatDocument, formatStackdriver}
	// aligners and reducers are the API's, as its reference lists them.
	aligners = []string{"ALIGN_NONE", "ALIGN_DELTA", "ALIGN_RATE", "ALIGN_INTERPOLATE", "ALIGN_NEXT_OLDER", "ALIGN_MIN", "ALIGN_MAX", "ALIGN_MEAN", "ALIGN_COUNT", "ALIGN_SUM", "ALIGN_STDDEV", "ALIGN_COUNT_TRUE", "ALIGN_COUNT_FALSE", "ALIGN_FRACTION_TRUE", "ALIGN_PERCENTILE_99", "ALIGN_PERCENTILE_95", "ALIGN_PERCENTILE_50", "ALIGN_PERCENTILE_05", "ALIGN_PERCENT_CHANGE"}
	reducers = []string{"REDUCE_NONE", "REDUCE_MEAN", "REDUCE_MIN", "REDUCE_MAX", "REDUCE_SUM", "REDUCE_STDDEV", "REDUCE_COUNT", "REDUCE_COUNT_TRUE", "REDUCE_COUNT_FALSE", "REDUCE_FRACTION_TRUE", "REDUCE_PERCENTILE_99", "REDUCE_PERCENTILE_95", "REDUCE_PERCENTILE_50", "REDUCE_PERCENTILE_05"}
	// metricTypePattern is a metric type, or the start of one for a prefix:
	// a service's domain, a slash, and the type's path, none of whose parts
	// is . or .., which a call's path would take for a step up.
	metricTypePattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*(/[A-Za-z0-9_./-]*)?$`)
	// metadataLabelPattern is an entry of metadata_labels.
	metadataLabelPattern = regexp.MustCompile(`^(system|user)\.[A-Za-z0-9_.-]{1,100}$`)
	// projectPattern is a project's ID, with the domain some older ones
	// have, or its number.
	projectPattern = regexp.MustCompile(`^(([a-z0-9.-]+:)?[a-z][a-z0-9-]{4,28}[a-z0-9]|[0-9]{1,20})$`)
	// numberPattern is a folder's or an organization's number.
	numberPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
	// gcpValue is what a placeholder's value may hold, so it cannot change
	// the filter it lands in: letters, digits and _ - . / : @ % + ~.
	gcpValue = regexp.MustCompile(`^[A-Za-z0-9_./:@%+~-]*$`)
)

func init() {
	fetch.RegisterRequestType(&fetch.RequestType{
		Name: fetch.RequestTypeGCPMonitoring,
		Fields: []string{
			"format", "tls", "retry", "max_response_bytes",
			"enable_http2", "new_connection", "ip_family", "rate_limit",
			"proxy_url", "proxy_basic_auth_file",
		},
		Config:       GCPMonitoringConfig{},
		KeyRules:     gcpKeyRules,
		SchemaRule:   func() map[string]any { return map[string]any{"required": []string{"metrics"}} },
		Overrides:    []string{"timeout", "insecure_skip_verify", "retry_attempts", "retry_backoff", "ip_family", fetch.PathParamPrefix},
		TargetFields: []string{"timeout", "insecure_skip_verify", "retry", "rate_limit", "tls", "ip_family"},
		Requester:    gcpRequester{},
		Families: []string{
			"http_exporter_gcpmonitoring_calls_total", "http_exporter_gcpmonitoring_refused_calls_total", "http_exporter_gcpmonitoring_series_returned_total",
			"http_exporter_gcpmonitoring_duplicate_series_total", "http_exporter_gcpmonitoring_dropped_series_total",
		},
		Counts: collectorCount,
		Status: statusSection,
		JSONDocument: func(c *model.Collector) string {
			if c.Request.Format == formatStackdriver {
				return ""
			}
			return "the JSON document a gcpmonitoring collector makes of the time series it reads"
		},
		CheckOverride:      fetch.HTTP.CheckIPFamilyOverride,
		CheckTargetRequest: checkTargetRequest,
		CheckFiles:         checkFiles,
		Follow:             follow,
		Templates:          gcpTemplates,
		TargetHint: func(*model.Collector) (string, string) {
			return "Project, folder or organization", "projects/my-project, folders/123 or organizations/456"
		},
		AnswerHint: "Paste what the exporter makes of Cloud Monitoring's answers, as the Response of a run shows it: the JSON document, or, with format stackdriver_exporter, the Prometheus text",
		UnusedParams: func(c *model.Collector, _ fetch.RequestOverrides, unused string) error {
			return fetch.UnusedParamsIn(c, unused, "its request.metrics' prefix, type and filter, its via and user_project, or its label values")
		},
	})
	fetch.TemplateEscapers[templateKind] = func(where, name, value string) (string, error) {
		if !gcpValue.MatchString(value) {
			return "", fmt.Errorf("%s: the value of %s, %q, may hold only letters, digits and _ - . / : @ %% + ~, since it lands in a Cloud Monitoring filter, where anything else could change the filter", where, name, value)
		}
		return value, nil
	}
}

// gcpRequester is the gcpmonitoring request type's Requester.
type gcpRequester struct{}

// Validate checks a gcpmonitoring collector's request and fills in its
// defaults.
func (gcpRequester) Validate(c *model.Collector) error {
	r := gcpRequest(c)
	at := fmt.Sprintf("collector %q request", c.Name)
	if r.APIURL == "" {
		r.APIURL = defaultEndpoint
	}
	r.APIURL = strings.TrimRight(r.APIURL, "/")
	if u, err := url.Parse(r.APIURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s.api_url %q is no http or https URL of the API", at, r.APIURL)
	}
	if fetch.IsSecretReference(r.CredentialsFile) {
		return fmt.Errorf("%s.credentials_file is a reference to a secret store; name the service account's key file", at)
	}
	defaults(&r)
	if c.Request.Format == "" {
		c.Request.Format = formatDocument
	}
	if err := checkKeys(at, c, &r); err != nil {
		return err
	}
	if r.IngestDelay != ingestDelayAuto {
		if d, err := time.ParseDuration(r.IngestDelay); err != nil || d < 0 {
			return fmt.Errorf("%s.ingest_delay is %q; want auto, each type's own delay, or a duration such as 4m", at, r.IngestDelay)
		}
	}
	for _, key := range []struct{ name, value string }{{"via", r.Via}, {"user_project", r.UserProject}} {
		if key.value != "" && !fetch.HasPathParams(key.value) && !projectPattern.MatchString(strings.TrimPrefix(key.value, "projects/")) {
			return fmt.Errorf("%s.%s %q is no project; write its ID, as my-project or projects/my-project", at, key.name, key.value)
		}
	}
	for i, label := range r.MetadataLabels {
		if !metadataLabelPattern.MatchString(label) {
			return fmt.Errorf("%s.metadata_labels[%d] %q is no label of a series' metadata; write system.<name> or user.<name>, as system.machine_type", at, i, label)
		}
		if slices.Contains(r.MetadataLabels[:i], label) {
			return fmt.Errorf("%s.metadata_labels lists %s twice", at, label)
		}
	}
	for i, m := range r.Metrics {
		if a := m.Aggregation; a != nil && a.AlignmentPeriod == 0 && a.Aligner != "" && a.Aligner != "ALIGN_NONE" {
			aligned := *a
			aligned.AlignmentPeriod = model.Duration(time.Minute)
			r.Metrics[i].Aggregation, m.Aggregation = &aligned, &aligned
		}
		if err := checkMetric(fmt.Sprintf("%s.metrics[%d]", at, i), m, time.Duration(r.Lookback)); err != nil {
			return err
		}
	}
	c.Request.Own = r
	return fetch.HTTP.ValidateRequest(c)
}

// checkKeys checks the request's keys of one value each, at at.
func checkKeys(at string, c *model.Collector, r *GCPMonitoringConfig) error {
	switch {
	case len(r.Metrics) == 0:
		return fmt.Errorf("%s.metrics is required: list what to read, as - prefix: compute.googleapis.com/instance/cpu/", at)
	case len(r.Metrics) > maxMetrics:
		return fmt.Errorf("%s.metrics has %d entries, more than %d", at, len(r.Metrics), maxMetrics)
	case !slices.Contains(scopes, r.Scope):
		return fmt.Errorf("%s.scope is %q; want own or scope", at, r.Scope)
	case r.Via != "" && r.Scope != scopeOwn:
		return fmt.Errorf("%s.via names the scoping project a target is read through, with scope own; scope scope reads the target's own metrics scope", at)
	case !slices.Contains(deltas, r.Deltas):
		return fmt.Errorf("%s.deltas is %q; want counter or gauge", at, r.Deltas)
	case !slices.Contains(formats, c.Request.Format):
		return fmt.Errorf("%s.format is %q; want document or stackdriver_exporter", at, c.Request.Format)
	case c.Request.Format == formatStackdriver && c.Decoder.Type != "" && c.Decoder.Type != "auto" && c.Decoder.Type != "prometheus":
		return fmt.Errorf("collector %q decodes with %s, but request.format stackdriver_exporter answers Prometheus text; leave decoder.type out, or set prometheus", c.Name, c.Decoder.Type)
	case r.Timestamps && c.Request.Format != formatStackdriver:
		return fmt.Errorf("%s.timestamps is for format stackdriver_exporter; a document carries each point's time as its end_time", at)
	case r.Lookback < 0 || r.DeltaTTL < 0 || r.DescriptorTTL < 0:
		return fmt.Errorf("%s has a negative lookback, delta_ttl or descriptor_ttl", at)
	case r.Concurrency < 1 || r.Concurrency > maxConcurrency:
		return fmt.Errorf("%s.concurrency is %d; want 1 to %d", at, r.Concurrency, maxConcurrency)
	case r.PageSize < 1 || r.PageSize > maxPageSize:
		return fmt.Errorf("%s.page_size is %d; want 1 to %d", at, r.PageSize, maxPageSize)
	case len(r.MetadataLabels) > maxMetadataLabels:
		return fmt.Errorf("%s.metadata_labels has %d entries, more than %d", at, len(r.MetadataLabels), maxMetadataLabels)
	}
	return nil
}

// defaults fills in what a request leaves out.
func defaults(r *GCPMonitoringConfig) {
	if r.Scope == "" {
		r.Scope = scopeOwn
	}
	if r.ActiveOnly == nil {
		yes := true
		r.ActiveOnly = &yes
	}
	if r.Lookback == 0 {
		r.Lookback = model.Duration(defaultLookback)
	}
	if r.IngestDelay == "" {
		r.IngestDelay = ingestDelayAuto
	}
	if r.Deltas == "" {
		r.Deltas = deltasCounter
	}
	if r.DeltaTTL == 0 {
		r.DeltaTTL = model.Duration(defaultDeltaTTL)
	}
	if r.DescriptorTTL == 0 {
		r.DescriptorTTL = model.Duration(defaultDescriptorTTL)
	}
	if r.Concurrency == 0 {
		r.Concurrency = defaultConcurrency
	}
	if r.PageSize == 0 {
		r.PageSize = defaultPageSize
	}
}

// checkMetric checks an entry of request.metrics, where at names it.
func checkMetric(at string, m Metric, window time.Duration) error {
	switch {
	case (m.Prefix == "") == (m.Type == ""):
		return fmt.Errorf("%s needs one of prefix, every type under it, and type, one type", at)
	case m.Prefix != "" && !fetch.HasPathParams(m.Prefix) && !isMetricType(m.Prefix):
		return fmt.Errorf("%s.prefix %q is no start of a metric type, such as compute.googleapis.com/instance/", at, m.Prefix)
	case m.Type != "" && !fetch.HasPathParams(m.Type) && (!isMetricType(m.Type) || !strings.Contains(m.Type, "/") || strings.HasSuffix(m.Type, "/")):
		return fmt.Errorf("%s.type %q is no metric type, such as compute.googleapis.com/instance/cpu/utilization", at, m.Type)
	case strings.ContainsFunc(m.Filter, func(r rune) bool { return r < 0x20 }):
		return fmt.Errorf("%s.filter has a control character", at)
	}
	a := m.Aggregation
	if a == nil {
		return nil
	}
	period := time.Duration(a.AlignmentPeriod)
	switch {
	case a.Aligner == "":
		return fmt.Errorf("%s.aggregation needs an aligner, and a reducer to combine series", at)
	case a.Aligner != "" && !slices.Contains(aligners, a.Aligner):
		return fmt.Errorf("%s.aggregation.aligner %q is none of Cloud Monitoring's, such as ALIGN_MEAN, ALIGN_RATE or ALIGN_DELTA", at, a.Aligner)
	case a.Reducer != "" && !slices.Contains(reducers, a.Reducer):
		return fmt.Errorf("%s.aggregation.reducer %q is none of Cloud Monitoring's, such as REDUCE_SUM or REDUCE_MEAN", at, a.Reducer)
	case a.Reducer != "" && a.Reducer != "REDUCE_NONE" && a.Aligner == "ALIGN_NONE":
		return fmt.Errorf("%s.aggregation.reducer %s needs an aligner other than ALIGN_NONE, as the API requires", at, a.Reducer)
	case len(a.GroupBy) > 0 && (a.Reducer == "" || a.Reducer == "REDUCE_NONE"):
		return fmt.Errorf("%s.aggregation.group_by needs a reducer, which combines the series of each group", at)
	case period > window:
		return fmt.Errorf("%s.aggregation.alignment_period %s is longer than request.lookback %s, which would read no aligned point; lengthen the lookback", at, period, window)
	case period < 0 || period%time.Second != 0:
		return fmt.Errorf("%s.aggregation.alignment_period %s is not whole seconds", at, period)
	}
	for j, field := range a.GroupBy {
		if !groupByPattern.MatchString(field) {
			return fmt.Errorf("%s.aggregation.group_by[%d] %q is no label, such as resource.labels.zone or metric.labels.response_code", at, j, field)
		}
	}
	return nil
}

// isMetricType says text is a metric type, or the start of one, with no
// part . or ..
func isMetricType(text string) bool {
	return metricTypePattern.MatchString(text) && !slices.ContainsFunc(strings.Split(text, "/"), func(part string) bool { return part == "." || part == ".." })
}

// groupByPattern is a field a reducer groups by.
var groupByPattern = regexp.MustCompile(`^(resource\.labels|metric\.labels|metadata\.system_labels|metadata\.user_labels)\.[A-Za-z0-9_.-]+$|^(resource\.type|metric\.type|project)$`)

// CheckTarget checks a target: projects/<id>, a bare project ID,
// folders/<number> or organizations/<number>, the last two with scope scope
// and user_project.
func (gcpRequester) CheckTarget(c *model.Collector, target string, _ bool) error {
	_, err := resourceName(target)
	if err != nil {
		return err
	}
	r := gcpRequest(c)
	if !strings.HasPrefix(target, "projects/") && strings.Contains(target, "/") {
		if r.Scope == scopeOwn {
			return fmt.Errorf("names %s, but scope own reads one project's series; read a folder or an organization with scope scope", target)
		}
		if r.UserProject == "" {
			return fmt.Errorf("names %s, but a folder or an organization needs request.user_project, the project its metric types are listed in, which Cloud Monitoring lists for a project alone", target)
		}
	}
	return nil
}

// resourceName is the name a target gives a call, projects/<id>,
// folders/<number> or organizations/<number>.
func resourceName(target string) (string, error) {
	kind, id, found := strings.Cut(strings.TrimSpace(target), "/")
	if !found {
		kind, id = "projects", kind
	}
	switch {
	case kind == "projects" && projectPattern.MatchString(id),
		(kind == "folders" || kind == "organizations") && numberPattern.MatchString(id):
		return kind + "/" + id, nil
	}
	return "", fmt.Errorf("has the target %q, which is no project, folder or organization; write projects/<id>, a project's ID alone, folders/<number> or organizations/<number>", target)
}

// Label is the url label of a request: its target's name.
func (gcpRequester) Label(target string, _ *model.Collector, _ fetch.RequestOverrides) (string, error) {
	return resourceName(target)
}

// Method is the http_method label of a request.
func (gcpRequester) Method(*model.Collector, fetch.RequestOverrides) string { return "READ" }

// Display is a target as logs show it.
func (gcpRequester) Display(target string) string {
	if name, err := resourceName(target); err == nil {
		return name
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, target)
}

// checkTargetRequest checks a static target of a gcpmonitoring collector:
// its tls as http's, and an interval shorter than delta_ttl when DELTA
// types are counters, which a target read less often would lose between
// its scrapes, starting them again from zero each time.
func checkTargetRequest(c *model.Collector, t *model.StaticTarget) error {
	if r := gcpRequest(c); r.Deltas == deltasCounter && t.Interval > 0 && t.Interval >= r.DeltaTTL {
		return fmt.Errorf("target %q is read every %s, and collector %q keeps a DELTA counter unseen for delta_ttl, %s, so each of its scrapes would start the counters again; set the collector's request.delta_ttl above the interval, or deltas: gauge", t.Name, time.Duration(t.Interval), c.Name, time.Duration(r.DeltaTTL))
	}
	return fetch.HTTP.CheckTargetTLS(t)
}

// gcpTemplates are the type's templated keys: each entry's prefix, type
// and filter, and via and user_project.
func gcpTemplates(c *model.Collector, _ fetch.RequestOverrides) []fetch.TemplateField {
	r := gcpRequest(c)
	var out []fetch.TemplateField
	add := func(where, text string) {
		if fetch.HasPathParams(text) {
			out = append(out, fetch.TemplateField{Where: where, Text: text, Kind: templateKind})
		}
	}
	for i, m := range r.Metrics {
		add(fmt.Sprintf("request.metrics[%d].prefix", i), m.Prefix)
		add(fmt.Sprintf("request.metrics[%d].type", i), m.Type)
		add(fmt.Sprintf("request.metrics[%d].filter", i), m.Filter)
	}
	add("request.via", r.Via)
	add("request.user_project", r.UserProject)
	return out
}

// checkFiles reads the key file a collector names, as a scrape would, for
// --dry-run.
func checkFiles(c *model.Collector, _ *model.StaticTarget) []string {
	file := gcpRequest(c).CredentialsFile
	if file == "" {
		return nil
	}
	if _, err := fetch.ReadCredentialFile(file); err != nil {
		return []string{fmt.Sprintf("collector %q request.credentials_file: %v", c.Name, err)}
	}
	return nil
}

// gcpKeyRules is what the configuration schema says of the type's own keys.
func gcpKeyRules() map[string]map[string]any {
	return map[string]map[string]any{
		"api_url":                        {"description": "gcpmonitoring: the URL of Cloud Monitoring's API, https://monitoring.googleapis.com unless set, such as a private endpoint."},
		"credentials_file":               {"description": "gcpmonitoring: a service account's key file, used in place of the metadata server's token (Workload Identity, the VM's account); the GOOGLE_APPLICATION_CREDENTIALS environment variable names one when left out. The account needs roles/monitoring.viewer."},
		"metrics":                        {"minItems": 1, "maxItems": maxMetrics, "description": "gcpmonitoring, required: what is read, each entry every type under a prefix or one type, with a filter and an aggregation. See docs/GCPMONITORING.md#a-collector."},
		"metrics[].prefix":               {"minLength": 1, "description": "Every metric type that starts with it, as metricDescriptors.list lists them, such as compute.googleapis.com/instance/cpu/. May hold {{param_<name>}} placeholders."},
		"metrics[].type":                 {"minLength": 1, "description": "One metric type, such as loadbalancing.googleapis.com/https/request_count. May hold {{param_<name>}} placeholders."},
		"metrics[].filter":               {"description": "A Cloud Monitoring filter ANDed with the entry's type, such as resource.labels.zone = starts_with(\"europe-\"). May hold {{param_<name>}} placeholders, whose values may not change the filter."},
		"metrics[].aggregation":          {"description": "The read's aggregation, as the API names its parts: alignment_period, aligner (ALIGN_...), reducer (REDUCE_...) and group_by. A reducer returns one series per group, the lever on what a read costs."},
		"metrics[].aggregation.aligner":  {"enum": aligners, "description": "The per-series aligner."},
		"metrics[].aggregation.reducer":  {"enum": fetch.SchemaOptionalEnum(reducers), "description": "The cross-series reducer; it needs an aligner."},
		"metrics[].aggregation.group_by": {"items": map[string]any{"type": "string", "pattern": groupByPattern.String()}, "description": "The labels a reducer keeps a series for each value of, such as resource.labels.zone."},
		"scope":                          {"enum": fetch.SchemaOptionalEnum(scopes), "description": "gcpmonitoring: own, the default, reads the target project's series alone; scope reads every project the target's metrics scope monitors, one call per metric type, each series keeping its own project_id. See docs/GCPMONITORING.md#regional-scoping-projects."},
		"via":                            {"description": "gcpmonitoring, with scope own: the scoping project a call names in place of the target, so a project is read through its scope, with roles/monitoring.viewer on the scoping project alone. May hold {{param_<name>}} placeholders."},
		"user_project":                   {"description": "gcpmonitoring: the project a call is billed to, sent as X-Goog-User-Project; the project the call names when left out. Required for a folder or an organization target, whose metric types are listed in it. May hold {{param_<name>}} placeholders."},
		"active_only":                    {"description": "gcpmonitoring: list only the types with data in about the last 25 hours (activeOnly), so a prefix's unused types cost no call; true unless set false."},
		"metadata_labels":                {"maxItems": maxMetadataLabels, "uniqueItems": true, "items": map[string]any{"type": "string", "pattern": metadataLabelPattern.String()}, "description": "gcpmonitoring: labels from each series' metadata, system.<name> or user.<name>, such as system.machine_type, written metadata_system_<name> and metadata_user_<name>."},
		"lookback":                       {"description": "gcpmonitoring: how far back a read looks, 5m unless set; the newest point of each series in it is kept."},
		"ingest_delay":                   {"description": "gcpmonitoring: auto, the default, ends each type's window its descriptor's ingest delay ago; a duration ends every type's that long ago."},
		"deltas":                         {"enum": fetch.SchemaOptionalEnum(deltas), "description": "gcpmonitoring: counter, the default, sums a DELTA type's points into a counter across scrapes; gauge gives each point as it comes."},
		"delta_ttl":                      {"description": "gcpmonitoring: how long a DELTA counter is kept unseen before it is dropped, 30m unless set."},
		"descriptor_ttl":                 {"description": "gcpmonitoring: how long a listing of a prefix's types is kept, 1h unless set, shared by every collector and target that lists the same prefix of the same project."},
		"concurrency":                    {"minimum": 0, "maximum": maxConcurrency, "description": "gcpmonitoring: how many types a scrape reads at once, 4 unless set."},
		"page_size":                      {"minimum": 0, "maximum": maxPageSize, "description": "gcpmonitoring: the points a page of a read holds at most, 10000 unless set."},
		"timestamps":                     {"description": "gcpmonitoring, with format stackdriver_exporter: each sample carries its point's end time, so Prometheus stores when Google measured it."},
	}
}

// follow drops the kept state of the collectors no longer in force.
func follow(collectors []model.Collector, _ []model.StaticTarget) {
	names := map[string]bool{}
	files := map[string]bool{}
	for i := range collectors {
		if collectors[i].Request.Type == fetch.RequestTypeGCPMonitoring {
			names[collectors[i].Name] = true
			files[gcpRequest(&collectors[i]).CredentialsFile] = true
		}
	}
	keepDeltas(func(collector string) bool { return names[collector] })
	keepCounts(func(collector string) bool { return names[collector] })
	keepStatus(func(collector string) bool { return names[collector] })
	fetch.ForgetSharedGCPTokens(func(file string) bool { return files[file] })
}
