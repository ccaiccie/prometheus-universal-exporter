//go:build !select_request_types || request_type_localfile

package exporter

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A localfile collector reading a directory with request.files
// (fetch/filesource/directory.go, filebatch.go).

// dirCollector reads the files matching patterns under root, passing
// Prometheus text through.
func dirCollector(name, root string, patterns ...string) model.Collector {
	c := testutil.FileCollector(name, root, "")
	c.Request.Files = patterns
	return c
}

func mtime(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// The localfile request type reads a file under request.root
// (fetch/localfile/localfile.go).

const promFile = "# HELP app_jobs_total Jobs run.\n# TYPE app_jobs_total counter\napp_jobs_total{queue=\"default\"} 7\n"

func fileServer(t *testing.T, collectors ...model.Collector) *Server {
	t.Helper()
	cfg := &model.Config{Collectors: collectors}
	if err := config.Validate(cfg); err != nil {
		t.Fatal(err)
	}
	return NewServer(config.NewManager(cfg, "", testutil.QuietLogger(t)), "python3", testutil.QuietLogger(t))
}

func probeFile(t *testing.T, server *Server, query string) *httpResult {
	t.Helper()
	recorder := probeOnce(t, server, "/probe?"+query, nil)
	return &httpResult{code: recorder.Code, body: recorder.Body.String()}
}

type httpResult struct {
	code int
	body string
}

func (r *httpResult) must(t *testing.T, code int, fragments ...string) {
	t.Helper()
	if r.code != code {
		t.Fatalf("status=%d, want %d; body:\n%s", r.code, code, r.body)
	}
	for _, fragment := range fragments {
		if !strings.Contains(r.body, fragment) {
			t.Fatalf("body does not contain %q:\n%s", fragment, r.body)
		}
	}
}
