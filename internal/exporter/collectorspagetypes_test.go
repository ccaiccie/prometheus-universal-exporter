package exporter

import (
	"errors"
	"html"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// The collectors page asks for the target of a collector of every request
// type the build has as the type names it (fetch.RequestType.TargetHint):
// its label beside the field, and its forms in the field, "(optional)"
// after them when the target may be left out. A type that takes no target
// has a field that says to leave it out, and every other type names its
// target, rather than leaving the page's bare "Target".
func TestTheCollectorsPageAsksForTheTargetOfEveryType(t *testing.T) {
	cfg := &model.Config{}
	for name := range fetch.RequestTypes {
		cfg.Collectors = append(cfg.Collectors, model.Collector{Name: "c_" + name, Request: model.RequestConfig{Type: name}, Transform: model.TransformConfig{Type: "jq"}})
	}
	if len(cfg.Collectors) < 2 {
		t.Fatalf("the build has %d request types", len(cfg.Collectors))
	}
	server := NewServer(config.NewManager(cfg, "", testutil.QuietLogger(t)), "python3", testutil.QuietLogger(t))
	page := probeOnce(t, server, "/collectors", nil).Body.String()
	for i := range cfg.Collectors {
		c := &cfg.Collectors[i]
		prompt := fetch.TargetPromptOf(c)
		label, hint, field := prompt.Label, prompt.Hint, "required"
		switch {
		case prompt.None:
			label, hint, field = "Target", "none: leave it out", "disabled"
		case label == "" || hint == "":
			t.Errorf("the %s request type does not name its target", c.Request.Type)
			continue
		case !errors.Is(fetch.CheckTarget(c, "", false), fetch.ErrMissingTarget):
			hint, field = hint+" (optional)", ""
		}
		want := `<label for="` + c.Name + `-target">` + html.EscapeString(label) + "</label>\n" +
			`<input id="` + c.Name + `-target" type="text" name="target" placeholder="` + html.EscapeString(hint) + `"`
		if field != "" {
			want += " " + field
		}
		if !strings.Contains(page, want+">") {
			t.Errorf("the collectors page does not ask for a %s collector's target as\n%s>", c.Request.Type, want)
		}
	}
}
