package exporter

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/discovery"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/pagekit"
)

// The exporter's HTML pages are the landing page at / and the collectors
// page (collectorspage.go). The landing page, as Prometheus exporters
// usually have, says what is running and links the endpoints. On the
// collectors page a target can be probed by hand through each collector.
// Both read the configuration in force, so a reload shows on the next visit.
// Both list the collectors, so they are protected like /probe when the
// exporter's Basic Auth is on.

// landingDocs is where the pages point for documentation.
const landingDocs = "https://github.com/eenchev/prometheus-universal-exporter"

// pageStyle is the pages' shared stylesheet (pagekit.Style), with the
// style of a cell's long text (longtext.go).
var pageStyle = pagekit.Style + longStyle

// landingChanges is a row of the landing page's table of what the last
// reload changed: what of, how, how many, the names it gives and how many
// more it only counts.
type landingChanges struct {
	What, How   string
	Count, More int
	Names       []string
}

// landingStyle is the landing page's own: the table of what the last reload
// changed, a list a row, laid out as the status page's tables are.
var landingStyle = pageFile("landing.css")

// pagePolicy is the pages' Content-Security-Policy (pagekit.Policy).
const pagePolicy = pagekit.Policy

// renderPage executes t with data, a page with its bar (pagechrome.go), and
// writes it as HTML. The page is rendered whole before anything is written,
// so a failure is a clean 500 rather than half a page.
func (s *Server) renderPage(w http.ResponseWriter, t *template.Template, data framedPage) {
	s.renderHTML(w, t, data)
}

// renderFragment is renderPage for a part of a page, which a page's script
// swaps in, and which has no bar of its own.
func (s *Server) renderFragment(w http.ResponseWriter, t *template.Template, data any) {
	s.renderHTML(w, t, data)
}

// renderHTML is renderPage and renderFragment.
func (s *Server) renderHTML(w http.ResponseWriter, t *template.Template, data any) {
	var body bytes.Buffer
	if err := t.Execute(&body, data); err != nil {
		s.logger.Error("rendering a page failed", "page", t.Name(), "error", err)
		http.Error(w, "the page could not be rendered", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The pages list the configuration in force; a cached copy would not.
	w.Header().Set("Cache-Control", "no-store")
	// The collectors page takes target credentials, so no other site may
	// frame the pages and steer what is typed into them. The policy also
	// keeps the pages to what they are: their own inline style and script,
	// requests to the exporter itself, and forms sent nowhere else.
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", pagePolicy)
	_, _ = w.Write(body.Bytes())
}

// The pages link to each other and to the endpoints relatively — collectors,
// probe, not /collectors, /probe — so they keep working behind a reverse proxy
// that serves the exporter under a path of its own, such as /exporter/. The
// paths shown as text stay absolute: they are what the exporter answers.

type landingPage struct {
	// Chrome is the bar at the top of the page (pagechrome.go).
	Chrome                       pageChrome
	Version, Revision, GoVersion string
	SelfMetricsPath              string
	// SelfMetricsHref and StaticTargetsHref are the paths as relative links.
	SelfMetricsHref, StaticTargetsHref string
	Lifecycle                          bool
	// Debug links /debug, --web.debug at edit or full.
	Debug                bool
	Collectors           int
	StaticTargetsPath    string
	StaticTargets        int
	StaticTargetsViaOTLP int
	// StatusPath and StatusHref are the status page
	// (statictargetstatus.go), always linked: it has the recent probes.
	StatusPath, StatusHref string
	// Reloaded says a reload has put something in force since the exporter
	// started; ReloadedAt is when the last did, and ReloadChanges what it
	// changed (config.ReloadSummary).
	Reloaded                  bool
	ReloadedAt, ReloadChanges string
	// ReloadLists are those changes a list a row, and none when the reload
	// changed nothing.
	ReloadLists []landingChanges
	// FromAllocator is where the configuration came from in allocator
	// mode, nil when it is the files' (allocatormode.go).
	FromAllocator *configSource
	// Discovery is what the static target file in force discovers, nil
	// when it discovers nothing.
	Discovery *landingDiscovery
	Docs      string
}

// landingDiscovery is the landing page's summary of discovery: how many
// discovered_targets entries ask how many discovery sources, how many rules
// read how many observers, the targets they make, which sources or
// observers are failing (a few named, More counted), how many have not
// answered yet, and how many targets were left out.
type landingDiscovery struct {
	Entries, Sources, Rules, Observers int
	Targets, Waiting, LeftOut          int
	Failing                            []string
	More                               int
}

// landingFailingShown bounds the failing sources the landing page names.
const landingFailingShown = 5

// discoverySummary is the landing page's discovery summary of f, nil when
// f discovers nothing.
func (s *Server) discoverySummary(f *model.StaticTargetFile) *landingDiscovery {
	if f == nil || len(f.Discovered) == 0 && f.Rules == nil {
		return nil
	}
	d := &landingDiscovery{Entries: len(f.Discovered), Targets: len(config.TargetOrigins(f))}
	var failing []string
	sources, leftOut := s.manager.DiscoveryStatus()
	d.LeftOut, d.Rules = len(leftOut), len(s.manager.RulesStatus())
	for _, src := range sources {
		if src.Kind == discovery.FileStatic {
			d.Sources++
		} else {
			d.Observers++
		}
		switch src.Result {
		case discovery.ResultFailing:
			failing = append(failing, sourceName(src))
		case discovery.ResultPending:
			d.Waiting++
		}
	}
	d.Failing = failing[:min(len(failing), landingFailingShown)]
	d.More = len(failing) - len(d.Failing)
	return d
}

var landingTemplate = pageTemplate("landing", page("landing.html"))

func (s *Server) landingHandler(w http.ResponseWriter, _ *http.Request) {
	cfg, file := s.manager.InForce()
	build := BuildVersion()
	page := landingPage{
		Chrome:  s.chromeFor(pageHome),
		Version: build.Version, Revision: build.Revision, GoVersion: build.GoVersion,
		SelfMetricsPath:   s.selfMetricsEndpoint(),
		SelfMetricsHref:   relativeLink(s.selfMetricsEndpoint()),
		StaticTargetsHref: relativeLink(s.staticTargetsEndpoint()),
		Lifecycle:         s.lifecycle,
		Debug:             s.debug != DebugOff,
		Collectors:        len(cfg.Collectors),
		StaticTargetsPath: s.staticTargetsEndpoint(),
		StatusPath:        s.staticTargetsStatusEndpoint(),
		StatusHref:        relativeLink(s.staticTargetsStatusEndpoint()),
		Docs:              landingDocs,
	}
	if last, ok := s.manager.LastReload(); ok {
		page.Reloaded = true
		page.ReloadedAt = last.At.UTC().Format(time.RFC3339)
		page.ReloadChanges = last.Changes
		for _, list := range last.Lists {
			page.ReloadLists = append(page.ReloadLists, landingChanges{
				What: strings.ToUpper(list.What[:1]) + list.What[1:], How: list.How,
				Count: list.Count, Names: list.Names, More: list.More(),
			})
		}
	}
	page.FromAllocator = s.configSourceOf()
	page.Discovery = s.discoverySummary(file)
	for _, target := range staticTargetsOf(file) {
		page.StaticTargets++
		if target.ExportViaOTLP {
			page.StaticTargetsViaOTLP++
		}
	}
	s.renderPage(w, landingTemplate, page)
}

// relativeLink is path, an endpoint's absolute path, as a link relative to the
// pages, which are served at the root.
func relativeLink(path string) string { return strings.TrimPrefix(path, "/") }
