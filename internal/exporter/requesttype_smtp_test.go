//go:build request_type_smtp

package exporter

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// An smtp collector's probe gives the series its jq rules read from the
// document of the session, its label values filled from the probe; the
// verbose self-metrics label the scrape with smtp://host:port and how far the
// session went.
func TestAnSMTPCollectorProbe(t *testing.T) {
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		reader := bufio.NewReader(conn)
		_, _ = fmt.Fprint(conn, "220 mail.test ESMTP\r\n")
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch verb, _, _ := strings.Cut(strings.TrimSpace(line), " "); verb {
			case "EHLO":
				_, _ = fmt.Fprint(conn, "250-mail.test\r\n250-SIZE 1000\r\n250 8BITMIME\r\n")
			case "RCPT":
				_, _ = fmt.Fprint(conn, "550 5.1.1 no such user\r\n")
			case "QUIT":
				_, _ = fmt.Fprint(conn, "221 bye\r\n")
				return
			default:
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			}
		}
	})
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: mail
    request:
      type: smtp
      mail_from: probe@example.com
      rcpt_to: ["{{param_user}}@example.com"]
    transform:
      type: jq
    metrics:
      - name: smtp_size_limit_bytes
        expression: .size
      - name: smtp_recipient_accepted
        expression: .rcpt_to[0].accepted
        labels:
          - name: user
            value: "{{param_user}}"
          - name: code
            expression: .rcpt_to[0].code
  - name: mailpy
    request:
      type: smtp
    transform:
      type: python
      script: |
        metric(name="smtp_extensions", type="gauge", value=len(data["extensions"]), labels={"greeting": str(data["greeting"]["code"])})
    metrics: []
`)
	checkTypeProbe(t, server, typeProbe{
		query:     "/probe?collector=mail&param_user=nobody&target=" + stub.Addr,
		series:    `smtp_recipient_accepted{code="550",user="nobody"} 0` + "\n" + "smtp_size_limit_bytes 1000",
		refused:   "/probe?collector=mail&param_user=nobody&target=imap://" + stub.Addr,
		refusedAs: "a target of another scheme",
		scrape:    `http_exporter_scrapes_total{collector="mail",http_method="RCPT",url="smtp://` + stub.Addr + `"} 1`,
		counted:   []string{`http_exporter_smtp_commands_total{collector="mail"}`},
		present:   []string{`http_exporter_smtp_refused_total{collector="mail"}`},
	})
	checkPythonProbe(t, server, "/probe?collector=mailpy&target="+stub.Addr, `smtp_extensions{greeting="220"} 2`)
}
