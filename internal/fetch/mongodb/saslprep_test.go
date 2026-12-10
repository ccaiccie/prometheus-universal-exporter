package mongodb

import (
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/mongotest"
)

// SASLprep prepares a password as RFC 4013's examples (§ 3) say, and as
// the tables it names map, normalize and prohibit; an ASCII password is
// left as it is.
func TestSASLprep(t *testing.T) {
	for _, c := range []struct{ in, want, err string }{
		{"I\u00adX", "IX", ""},             // soft hyphen mapped to nothing
		{"user", "user", ""},               // no transformation
		{"USER", "USER", ""},               // case preserved
		{"ª", "a", ""},                     // NFKC
		{"Ⅸ", "IX", ""},                    // NFKC
		{"a b　c", "a b c", ""},             // spaces other than ASCII's made ASCII's
		{"p@ss w0rd!~", "p@ss w0rd!~", ""}, // ASCII punctuation
		{"אב", "אב", ""},                   // right-to-left alone
		{"\u0007", "", "prohibits"},        // a control character
		{"a", "", "prohibits"},            // private use
		{"ا1", "", "right-to-left"},        // does not end right-to-left
		{"אaב", "", "right-to-left"},       // mixed
		{"\xff", "", "not UTF-8"},
	} {
		got, err := saslPrep(c.in)
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("saslPrep(%q): %q, %v; want an error saying %q", c.in, got, err, c.err)
		case c.err == "" && (err != nil || got != c.want):
			t.Errorf("saslPrep(%q): %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

// A SCRAM-SHA-256 login prepares the password with SASLprep, as the server
// did when the user was made; SCRAM-SHA-1's is hashed as written. A
// password SASLprep refuses fails the scrape before anything is sent of it.
func TestAMongoDBLoginPreparesThePassword(t *testing.T) {
	s := replicaServer(t)
	s.Edit(func(s *mongotest.Server) { s.Users = map[string]string{"monitor": "IX"} })
	if doc, _, err := mongoDoc(t, mongoCollector(t, withAccount(t, "monitor", "I\u00adX")), s.Addr); err != nil || doc.ServerStatus == nil {
		t.Errorf("a password SASLprep maps: %v", err)
	}
	sha1 := func(password string) *model.Collector {
		return mongoCollector(t, func(c *model.Collector, own *MongoDBConfig) {
			withAccount(t, "monitor", password)(c, own)
			own.AuthMechanism = mechanismSHA1
		})
	}
	if _, _, err := mongoDoc(t, sha1("I\u00adX"), s.Addr); err == nil {
		t.Error("SCRAM-SHA-1 prepared the password")
	}
	if _, _, err := mongoDoc(t, mongoCollector(t, withAccount(t, "monitor", "a")), s.Addr); err == nil || !strings.Contains(err.Error(), `the SCRAM-SHA-256 login of "monitor": the password holds a character SASLprep prohibits`) {
		t.Errorf("a prohibited password: %v", err)
	}
}
