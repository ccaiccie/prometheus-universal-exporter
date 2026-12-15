package whois

import "testing"

// FuzzWhoisDocumentReadsAnyAnswer holds the reader of a WHOIS answer to any
// text: it reads its fields, never panicking, and no more of them than it
// keeps (go test -run=^$ -fuzz=FuzzWhoisDocumentReadsAnyAnswer ./internal/fetch/whois).
func FuzzWhoisDocumentReadsAnyAnswer(f *testing.F) {
	f.Add("Domain Name: EXAMPLE.COM\nRegistrar:\n   Organization: R\nRegistry Expiry Date: 2027-08-13T04:00:00Z\nName Server: A.IANA-SERVERS.NET\n>>> Last update <<<\n")
	f.Add("[Domain Name]  EXAMPLE.JP\n[有効期限]  2027/01/31\nNameservers\n  ns1.example\n\n% comment\n")
	f.Fuzz(func(t *testing.T, text string) {
		var d whoisDocument
		d.read(text)
		if len(d.Fields) > whoisMaxFields {
			t.Fatalf("%d fields", len(d.Fields))
		}
		_, _ = parseWhoisDomain(text)
		_, _ = parseWhoisServer(text)
	})
}
