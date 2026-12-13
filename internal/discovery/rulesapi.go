package discovery

import (
	"context"
	"fmt"
	"slices"
	"time"

	"gopkg.in/yaml.v3"
)

// Discovery rules are opt-in: observers that find endpoints, and rules that
// make targets of them (internal/discovery/rules). A build with the RulesTag
// build tag has them, registered as Rules. Any other build leaves Rules nil,
// and the exporter and the allocator refuse an observers list or a rule with
// RulesNotBuilt. This file holds what both sides share: the endpoint, and the
// engine the rules package implements.

// RulesTag is the build tag that builds the discovery rules in.
const RulesTag = "discovery_rules"

// Rules is the discovery rules engine, set by the rules package when the
// build has it; nil otherwise.
var Rules RulesEngine

// RulesNotBuilt is the refusal of what, such as "observers", in a build
// without the discovery rules.
func RulesNotBuilt(what string) error {
	return fmt.Errorf("%s needs the discovery rules, which this build leaves out: build with the %s tag (make build DISCOVERY_RULES=1, or the image built with --build-arg DISCOVERY_RULES=1)", what, RulesTag)
}

// ObserversKey is the key of the observers a rule reads, and of a file's
// observers.
const ObserversKey = "observers"

// RuleKeys are the keys that make a discovered_targets entry or a probe job
// a rule: one with any of them is read as a rule, so a build without the
// rules names the tag that has them, and one with the rules says what the
// rule lacks.
var RuleKeys = []string{ObserversKey, "match", "when", "from_annotations"}

// IsRule says a discovered_targets entry or a probe job, a mapping, is a
// rule: it has one of RuleKeys.
func IsRule(entry *yaml.Node) bool {
	if entry.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(entry.Content); i += 2 {
		if slices.Contains(RuleKeys, entry.Content[i].Value) {
			return true
		}
	}
	return false
}

// DefaultObserverRefresh is how often an observer that sets no
// refresh_interval is asked, so that a new endpoint makes its target within
// it, unless a flag sets the default of every source.
const DefaultObserverRefresh = 10 * time.Second

// EndpointVersion is the format version of an endpoint document as the
// allocator's leader shares it with the other instances. A follower that
// takes a document of another version keeps what it has.
const EndpointVersion = 1

// Endpoint is something an observer found: a pod, a port, a service, a node,
// a DNS record or a target group's target. Its key identifies it among its
// observer's endpoints and stays the same while it does. Fields holds its
// scalar fields by path, such as "pod.name" or "port", each written as text;
// Maps holds its map fields by path, such as "pod.labels". A field the
// endpoint has no value for is absent from both.
type Endpoint struct {
	Type     string                       `json:"type"`
	Key      string                       `json:"key"`
	Observer string                       `json:"observer"`
	Fields   map[string]string            `json:"fields,omitempty"`
	Maps     map[string]map[string]string `json:"maps,omitempty"`
}

// Observer is an observer as the rules see it: its name, its kind
// (kubernetes, dns_sd, file_sd or http_sd) and, of kubernetes, its role.
type Observer struct {
	Name, Kind, Role string
}

// The kinds of observer.
const (
	KindKubernetes = "kubernetes"
	KindDNSSD      = "dns_sd"
	KindFileSD     = "file_sd"
	KindHTTPSD     = "http_sd"
)

// EndpointTypeDNS is the type of a dns_sd observer's endpoints.
const EndpointTypeDNS = "dns"

// RuleOptions says how rules are read.
type RuleOptions struct {
	// Probe says the rules are probe jobs of a probe targets file, rather
	// than discovered_targets entries of a static target file.
	Probe bool
	// Standalone says the exporter reads them, without an allocator: it
	// leaves shard_key and weight_template out of what it makes.
	Standalone bool
	// Observers are the observers the rules may name.
	Observers []Observer
	// DefaultMaxTargets bounds the targets of a rule that sets no
	// max_targets.
	DefaultMaxTargets int
	// Collector says whether the configuration has the collector name, and
	// its request type.
	Collector func(name string) (requestType string, ok bool)
	// Check checks a target made of a sample endpoint at load, as Host.Check
	// checks one made of a found endpoint.
	Check func(m *Made) error
}

// Made is a target a rule made of an endpoint.
type Made struct {
	// Rule is the rule's name, Endpoint the endpoint's key and Observer
	// its observer.
	Rule, Endpoint, Observer string
	// Name is the target's name: the rule's, _ and the escaped key.
	Name string
	// Target is the target as filled.
	Target string
	// Node is the static target, of a discovered_targets rule: its name,
	// target, labels and the rule's other keys, filled.
	Node *yaml.Node
	// Labels, Params and Collector are a probe job rule's target's labels,
	// parameters and collector ("" for the job's).
	Labels, Params map[string]string
	Collector      string
	// ShardKey is what the target is allocated by, "" for its name, and
	// Weight its weight from weight_template, when HasWeight.
	ShardKey  string
	Weight    float64
	HasWeight bool
}

// The reasons a rule makes no target of an endpoint it matched.
const (
	SkipUnfilled  = "unfilled"
	SkipRefused   = "refused"
	SkipOverBound = "over_bound"
	SkipNameClash = "name_clash"
	SkipExclusive = "exclusive"
)

// SkipReasons are the reasons, in the order they are shown.
var SkipReasons = []string{SkipUnfilled, SkipRefused, SkipOverBound, SkipNameClash, SkipExclusive}

// Host is what evaluating rules asks of the exporter or the allocator.
type Host interface {
	// Check checks a made target as the host checks a target of its own;
	// an error refuses it.
	Check(m *Made) error
	// Written says a target of the name is written in the file, which a
	// made target may not take.
	Written(name string) bool
}

// CollectorHost is a Host that says the collectors in force, as
// RuleOptions.Collector does, in its place: the exporter's, which reads its
// rules before it has the configuration they are evaluated against.
type CollectorHost interface {
	Host
	Collector(name string) (requestType string, ok bool)
}

// RuleOutcome is what one rule made of the endpoints.
type RuleOutcome struct {
	Name string
	// File is the rule's file: FileStatic or FileProbe.
	File string
	// Observers are the observers the rule reads.
	Observers []string
	// Matched counts the endpoints it matched; Made are the targets it
	// made, in endpoint key order.
	Matched int
	Made    []*Made
	// Skipped counts the matched endpoints it made no target of, by
	// reason, and Errors the endpoints its when or from_annotations failed
	// on, the last of which is LastError.
	Skipped   map[string]int
	Errors    uint64
	LastError string
}

// The files a rule is of: a static target file's discovered_targets entry,
// or a probe targets file's job.
const (
	FileStatic = "static"
	FileProbe  = "probe"
)

// FileOf is the file of rules read as probe jobs or not.
func FileOf(probe bool) string {
	if probe {
		return FileProbe
	}
	return FileStatic
}

// Evaluation is what a rule set made of the endpoints, rule by rule in file
// order.
type Evaluation struct {
	Rules []*RuleOutcome
}

// RuleSet is the rules of one file, read and checked.
type RuleSet interface {
	// Names are the rules' names, in file order.
	Names() []string
	// Observers are the names of the observers the rules read.
	Observers() []string
	// ObserversOf are the names of the observers the rule reads, in the
	// order it lists them; none for a rule the set has not.
	ObserversOf(rule string) []string
	// Evaluate makes targets of the endpoints, by observer name. claimed
	// holds the endpoints an exclusive rule of a file evaluated before
	// took, by observer and key, and gets those of this one's. A trace,
	// when not nil, is told what its rule made of its endpoint, when the
	// set has the rule and no set evaluated before told it.
	Evaluate(endpoints map[string][]Endpoint, host Host, claimed map[string]bool, trace *Trace) *Evaluation
}

// Trace asks an evaluation what the rule made of the endpoint of the key:
// Lines say it, and why, line by line, and Known says a rule set evaluated
// has the rule.
type Trace struct {
	Rule, Key string
	Lines     []string
	Known     bool
}

// KubernetesQuery is what a kubernetes observer lists, and how.
type KubernetesQuery struct {
	// Observer is the observer's name, which its endpoints carry.
	Observer string
	// Role is pod, endpointslice, service or node.
	Role string
	// Namespaces are listed, or every namespace with AllNamespaces; with
	// neither, the pod's own namespace, read from ServiceAccountDir.
	Namespaces    []string
	AllNamespaces bool
	LabelSelector string
	// IncludeNotReady keeps the endpoints that are not ready.
	IncludeNotReady bool
	// AddressType is IPv4 or IPv6 to take EndpointSlices of that type
	// alone, "" for both.
	AddressType string
	// Timeout bounds the whole listing, and Limit the endpoints it may give.
	Timeout time.Duration
	Limit   int
	// ServiceAccountDir holds the pod's token, the cluster's CA and its
	// namespace.
	ServiceAccountDir string
	// PageSize is how many objects a page asks for at first, MaxPageBytes
	// how large a page may be, and Smaller is told, once a path is listed,
	// that a page of it was too large and the page size the listing fell
	// to (InClusterListing.Smaller).
	PageSize, MaxPageBytes int
	Smaller                func(path string, size int)
}

// RulesEngine is the discovery rules, as a build with RulesTag has them.
type RulesEngine interface {
	// ReadRules reads and checks the rule entries of a file: the
	// discovered_targets entries, or probe jobs, that have observers.
	ReadRules(entries []*yaml.Node, o RuleOptions) (RuleSet, error)
	// Roles are the kubernetes roles an observer may take.
	Roles() []string
	// Endpoints are the endpoints of what a dns_sd, file_sd or http_sd
	// observer found, sorted by key.
	Endpoints(observer, kind string, found []Target) []Endpoint
	// ListKubernetes lists what a kubernetes observer finds.
	ListKubernetes(ctx context.Context, q KubernetesQuery) ([]Endpoint, error)
}
