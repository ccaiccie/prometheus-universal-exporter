//go:build !select_request_types || request_type_http

package exporter

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The debug page's script is JavaScript Node can parse, in every form the
// page takes: at edit and at full, opened on the playground or on a
// configured collector, and with the OTLP tab. The other tests read the
// script as text; a slip such as a name declared twice would leave the
// page doing nothing, which only parsing it shows.
func TestTheDebugPagesScriptParses(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: the debug page's script is parsed by Node")
	}
	plain := debugPageServer(t, &model.Config{Collectors: []model.Collector{roomsCollector("rooms")}})
	withOTLP := otlpDebugServer(t, "http://127.0.0.1:1/v1/metrics", func(c *model.OTLPConfig) {
		c.Logs.Enabled, c.Traces.Enabled = true, true
	})
	scripts := regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	dir := t.TempDir()
	for name, page := range map[string]string{
		"edit":       getPage(t, plain, "/debug"),
		"configured": getPage(t, plain, "/debug?collector=rooms"),
		"otlp":       getPage(t, withOTLP, "/debug?collector=rooms"),
		"full": func() string {
			plain.SetDebug(DebugFull)
			defer plain.SetDebug(DebugEdit)
			return getPage(t, plain, "/debug?collector=rooms")
		}(),
	} {
		found := scripts.FindAllStringSubmatch(page, -1)
		if len(found) == 0 {
			t.Fatalf("%s: the page has no script", name)
		}
		for i, m := range found {
			file := filepath.Join(dir, name+string(rune('a'+i))+".js")
			if err := os.WriteFile(file, []byte(m[1]), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
				t.Errorf("%s: script %d does not parse: %v\n%s", name, i, err, out)
			}
		}
	}
}
