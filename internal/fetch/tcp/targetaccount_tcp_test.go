package tcp

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A tcp static target's own tls block is checked as the collector's is: a
// client certificate needs both files, server_name is a host's name, and
// no value takes a placeholder. An account is no tcp target's to set. The
// label of a target with its own block is tls://.
func TestATCPStaticTargetsTLSIsChecked(t *testing.T) {
	c := tcpCollector(t)
	ca := &model.TLSConfig{CAFile: "/ca.pem", Set: true}
	testutil.CheckTargetRequests(t, c.Name, func(s *model.StaticTarget) error { return fetch.CheckTargetRequest(s, c) }, map[string]testutil.TargetCase{
		"a tls block":                   {Target: "cache.internal:11211", Request: model.TargetRequestConfig{TLS: ca}, Want: ""},
		"an empty tls block":            {Target: "cache.internal:11211", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{Set: true}}, Want: ""},
		"half a client certificate":     {Target: "cache.internal:11211", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{CertFile: "/c.pem", Set: true}}, Want: "only one of cert_file and key_file"},
		"a server name that is no host": {Target: "cache.internal:11211", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{ServerName: "a/b", Set: true}}, Want: `request.tls.server_name "a/b"`},
		"a placeholder in the tls":      {Target: "cache.internal:11211", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{CertFile: "{{param_c}}", KeyFile: "/k", Set: true}}, Want: "has a placeholder"},
		"a password":                    {Target: "cache.internal:11211", Request: model.TargetRequestConfig{PasswordFile: "/p"}, Want: "sets request.password_file, which does not apply"},
	})
	target := &model.StaticTarget{Name: "x", Collector: c.Name, Target: "cache.internal:11211", Request: model.TargetRequestConfig{TLS: ca}}
	if label, err := fetch.RequestLabelFor(target.Target, c, fetch.TargetOverrides(target)); err != nil || label != "tls://cache.internal:11211" {
		t.Errorf("the label of a target with its own tls block: %q, %v", label, err)
	}
}

// --dry-run reads a tcp static target's own tls files, as a scrape of it
// would, under the target's name.
func TestATCPStaticTargetsFilesAreReadByTheDryRun(t *testing.T) {
	c := tcpCollector(t)
	testutil.CheckTargetFilesAreRead(t, c.Name, false, func(file string) model.TargetRequestConfig { return model.TargetRequestConfig{PasswordFile: file} }, func(s *model.StaticTarget) []string { return fetch.FileWarnings(c, s) })
}
