//go:build !select_request_types || request_type_http

package config

import (
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// The answer to a HEAD request has no body, and the json and xml decoders
// fail on an empty one, so a collector that sends HEAD and names either,
// or a static target that sends HEAD for such a collector, is refused when
// the configuration loads rather than failing every scrape. A decoder that
// reads an empty body, none, auto (a Content-Type away from it), and a
// chain, whose answer is its steps', load.
func TestAHeadRequestWithADecoderThatNeedsABodyIsRefused(t *testing.T) {
	collector := func(method, decoder, transform, extra string) string {
		expression := map[string]string{"jq": ".a", "xpath": "//a"}[transform]
		return "collectors:\n  - name: site\n    request:\n      type: http\n      method: " + method + "\n" + extra +
			"    decoder: {type: " + decoder + "}\n    transform: {type: " + transform + "}\n    metrics: [{name: m, expression: '" + expression + "'}]\n"
	}
	for name, tc := range map[string]struct{ doc, want string }{
		"json":       {collector("HEAD", "json", "jq", ""), `collector "site" decodes with json, which fails on an empty body, but sends method HEAD, whose answer has none, so every scrape would fail to decode it; set decoder.type to none to read only the status and the headers, or use GET`},
		"xml":        {collector("head", "xml", "xpath", ""), `collector "site" decodes with xml, which fails on an empty body, but sends method HEAD`},
		"none":       {collector("HEAD", "none", "jq", ""), ""},
		"yaml":       {collector("HEAD", "yaml", "jq", ""), ""},
		"auto":       {collector("HEAD", "auto", "jq", ""), ""},
		"GET":        {collector("GET", "json", "jq", ""), ""},
		"chain":      {collector("HEAD", "auto", "jq", "      then: [{name: next, path: /next}]\n"), ""},
		"chain json": {collector("HEAD", "json", "jq", "      then: [{name: next, path: /next}]\n"), ""},
	} {
		_, err := Load(testutil.WriteFile(t, "config.yaml", tc.doc))
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want an error holding %q", name, err, tc.want)
		}
	}
	cfg, err := Load(testutil.WriteFile(t, "config.yaml", collector("GET", "json", "jq", "")))
	if err != nil {
		t.Fatal(err)
	}
	for method, want := range map[string]string{
		"HEAD": `target "t": request.method is HEAD, but collector "site" decodes with json, which fails on an empty body, and the answer to a HEAD request has none, so every scrape would fail to decode it; leave request.method out, or give the collector decoder.type none`,
		"head": `request.method is HEAD`,
		"GET":  "",
	} {
		file, err := LoadStaticTargets(testutil.WriteFile(t, "targets.yaml", "interval: 1m\ntargets:\n  - name: t\n    collector: site\n    target: https://example.com\n    request: {method: "+method+"}\n"))
		if err == nil {
			if err = ValidateStaticTargets(file); err == nil {
				err = ValidateStaticTargetsAgainst(file, cfg)
			}
		}
		switch {
		case want == "" && err != nil:
			t.Errorf("target %s: %v", method, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("target %s: %v, want an error holding %q", method, err, want)
		}
	}
}
