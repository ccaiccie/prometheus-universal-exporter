package redis

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A redis static target's own account and tls block are checked as the
// collector's are: a username needs the target's password_file, a user's
// name holds no blank, a password_file is not blanks alone, a client
// certificate needs both files, server_name is a host's name, and a
// redis:// target asks for plaintext, which its own tls block contradicts.
// None of them takes a placeholder, and bind_dn is ldap's. The label of a
// target with its own block is rediss://.
func TestARedisStaticTargetsAccountAndTLSAreChecked(t *testing.T) {
	c := redisCollector(t, func(c *model.Collector) { c.Request.Username, c.Request.PasswordFile = "exporter", "/secrets/exporter" })
	ca := &model.TLSConfig{CAFile: "/ca.pem", Set: true}
	testutil.CheckTargetRequests(t, c.Name, func(s *model.StaticTarget) error { return fetch.CheckTargetRequest(s, c) }, map[string]testutil.TargetCase{
		"an account and a tls block":      {Target: "rediss://cache.internal", Request: model.TargetRequestConfig{Username: "tenant", PasswordFile: "/secrets/tenant", TLS: ca}, Want: ""},
		"the collector's user's password": {Target: "cache.internal", Request: model.TargetRequestConfig{PasswordFile: "/secrets/tenant"}, Want: ""},
		"an empty tls block":              {Target: "cache.internal", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{Set: true}}, Want: ""},
		"a username alone":                {Target: "cache.internal", Request: model.TargetRequestConfig{Username: "tenant"}, Want: "sets request.username without request.password_file"},
		"a username with a blank":         {Target: "cache.internal", Request: model.TargetRequestConfig{Username: "a b", PasswordFile: "/p"}, Want: `request.username "a b" is not an ACL user's name`},
		"a password file of blanks":       {Target: "cache.internal", Request: model.TargetRequestConfig{PasswordFile: "  "}, Want: "request.password_file is blanks alone"},
		"a placeholder in the user":       {Target: "cache.internal", Request: model.TargetRequestConfig{Username: "{{param_user}}", PasswordFile: "/p"}, Want: "request.username \"{{param_user}}\" has a placeholder"},
		"a placeholder in the file":       {Target: "cache.internal", Request: model.TargetRequestConfig{PasswordFile: "/{{param_x}}"}, Want: "request.password_file \"/{{param_x}}\" has a placeholder"},
		"half a client certificate":       {Target: "cache.internal", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{CertFile: "/c.pem", Set: true}}, Want: "only one of cert_file and key_file"},
		"a placeholder in the tls":        {Target: "cache.internal", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{CAFile: "/{{param_ca}}", Set: true}}, Want: "request.tls.ca_file \"/{{param_ca}}\" has a placeholder"},
		"a server name that is no host":   {Target: "cache.internal", Request: model.TargetRequestConfig{TLS: &model.TLSConfig{ServerName: "a b", Set: true}}, Want: `request.tls.server_name "a b"`},
		"redis:// with its own tls":       {Target: "redis://cache.internal", Request: model.TargetRequestConfig{TLS: ca}, Want: "asks for plaintext with redis://, but sets request.tls of its own"},
		"an ldap account":                 {Target: "cache.internal", Request: model.TargetRequestConfig{BindDN: "cn=a", PasswordFile: "/p"}, Want: "sets request.bind_dn, which does not apply"},
		"an ssh key":                      {Target: "cache.internal", Request: model.TargetRequestConfig{PrivateKeyFile: "/k"}, Want: "sets request.private_key_file, which does not apply"},
	})
	target := &model.StaticTarget{Name: "x", Collector: c.Name, Target: "cache.internal", Request: model.TargetRequestConfig{TLS: ca}}
	if label, err := fetch.RequestLabelFor(target.Target, c, fetch.TargetOverrides(target)); err != nil || label != "rediss://cache.internal:6379/0" {
		t.Errorf("the label of a target with its own tls block: %q, %v", label, err)
	}
}

// --dry-run reads a redis static target's own password and tls files, as
// a scrape of it would, and says what it would fail on under the target's
// name; a target that names none of its own leaves the collector's to be
// warned of as the collector's.
func TestARedisStaticTargetsFilesAreReadByTheDryRun(t *testing.T) {
	c := redisCollector(t, func(c *model.Collector) { c.Request.PasswordFile = "/missing/collector" })
	testutil.CheckTargetFilesAreRead(t, c.Name, true, func(file string) model.TargetRequestConfig { return model.TargetRequestConfig{PasswordFile: file} }, func(s *model.StaticTarget) []string { return fetch.FileWarnings(c, s) })
}
