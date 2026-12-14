//go:build request_type_smtp && request_type_imap && request_type_pop3 && (!select_request_types || request_type_http)

package exporter

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/config"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// mailTimeline is the requests of a debug run of collector of config, its
// password, in the file PASSWORD names, s3cret-pw: they show no password,
// and each phase lies within its request's bar.
func mailTimeline(t *testing.T, config_, collector, target string) []debugShownRequest {
	t.Helper()
	dir := t.TempDir()
	password := testutil.WriteIn(t, dir, "password", "s3cret-pw\n")
	cfg, err := config.Load(testutil.WriteIn(t, dir, "config.yaml", strings.ReplaceAll(config_, "PASSWORD", password)))
	if err != nil {
		t.Fatal(err)
	}
	server := debugPageServer(t, cfg)
	server.SetDebug(DebugFull)
	answer := postRun(t, server, map[string]any{"configured": collector, "target": target}, http.StatusOK)
	shown, _ := json.Marshal(answer)
	if strings.Contains(string(shown), "s3cret-pw") {
		t.Errorf("the run shows the password: %s", shown)
	}
	for _, r := range answer.Requests {
		if r.StartMS == nil || r.DurationMS == nil {
			t.Fatalf("%s is not timed", r.Method)
		}
		for _, p := range r.Phases {
			if p.StartMS < *r.StartMS-0.002 || p.EndMS > *r.StartMS+*r.DurationMS+0.002 {
				t.Errorf("%s's phase %s, %.3f-%.3f, lies outside its bar, %.3f for %.3f", r.Method, p.Name, p.StartMS, p.EndMS, *r.StartMS, *r.DurationMS)
			}
		}
	}
	return answer.Requests
}

// shownRequests is each request's method, its phases in brackets, and ! if
// it failed.
func shownRequests(requests []debugShownRequest) string {
	var shown []string
	for _, r := range requests {
		var s strings.Builder
		s.WriteString(r.Method)
		for _, p := range r.Phases {
			s.WriteString("[" + p.Name + "]")
		}
		if r.Failed {
			s.WriteString("!")
		}
		shown = append(shown, s.String())
	}
	return strings.Join(shown, " ")
}

// A debug run of an smtp collector shows a request per command, STARTTLS's
// bar holding the handshake it began, AUTH's credential masked; a refused
// recipient's RCPT is failed.
func TestAnSMTPDebugRunsTimeline(t *testing.T) {
	stub := testutil.NewStartTLSStub(t, func(conn net.Conn, upgrade func() (net.Conn, error)) {
		reader := bufio.NewReader(conn)
		_, _ = fmt.Fprint(conn, "220 mail.test ESMTP\r\n")
		secured := false
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch verb, arg, _ := strings.Cut(strings.TrimSpace(line), " "); verb {
			case "EHLO":
				if secured {
					_, _ = fmt.Fprint(conn, "250-mail.test\r\n250 AUTH PLAIN\r\n")
				} else {
					_, _ = fmt.Fprint(conn, "250-mail.test\r\n250 STARTTLS\r\n")
				}
			case "STARTTLS":
				_, _ = fmt.Fprint(conn, "220 go ahead\r\n")
				if conn, err = upgrade(); err != nil {
					return
				}
				reader, secured = bufio.NewReader(conn), true
			case "AUTH":
				_, _ = fmt.Fprint(conn, "235 ok\r\n")
			case "RCPT":
				if strings.Contains(arg, "nobody@") {
					_, _ = fmt.Fprint(conn, "550 no such user\r\n")
				} else {
					_, _ = fmt.Fprint(conn, "250 OK\r\n")
				}
			case "QUIT":
				_, _ = fmt.Fprint(conn, "221 bye\r\n")
				return
			default:
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			}
		}
	})
	collector := func(name, rcpt string) string {
		return `
  - name: ` + name + `
    request:
      type: smtp
      username: monitor
      password_file: PASSWORD
      mail_from: a@example.com
      rcpt_to: [` + rcpt + `]
      tls: {ca_file: ` + stub.CAFile + `}
    transform: {type: jq}
    metrics: [{name: smtp_up, expression: 1}]`
	}
	config_ := "collectors:" + collector("mail", "b@example.com") + collector("nobody", "nobody@example.com") + "\n"
	requests := mailTimeline(t, config_, "mail", stub.Addr)
	if got := shownRequests(requests); got != "CONNECT[connection.connect] EHLO STARTTLS[connection.tls] EHLO AUTH MAIL RCPT RSET QUIT" {
		t.Errorf("the requests are %s", got)
	}
	if auth := requests[4]; strings.Join(auth.Headers, " ") != "Smtp-Command: AUTH PLAIN ***" {
		t.Errorf("AUTH shows %v", auth.Headers)
	}
	if got := shownRequests(mailTimeline(t, config_, "nobody", stub.Addr)); !strings.Contains(got, " RCPT! ") {
		t.Errorf("the refused recipient's requests are %s", got)
	}
}

// A debug run of an imap collector shows a request per command, LOGIN's
// password masked, and each mailbox's STATUS, and EXAMINE and SEARCH of a
// count; a mailbox the server has not is a failed STATUS.
func TestAnIMAPDebugRunsTimeline(t *testing.T) {
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		reader := bufio.NewReader(conn)
		_, _ = fmt.Fprint(conn, "* OK mail.test ready\r\n")
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			tag, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
			switch verb, args, _ := strings.Cut(rest, " "); verb {
			case "STATUS":
				if !strings.HasPrefix(args, `"INBOX"`) {
					_, _ = fmt.Fprintf(conn, "%s NO no such mailbox\r\n", tag)
					break
				}
				_, _ = fmt.Fprintf(conn, "* STATUS INBOX (MESSAGES 12 UNSEEN 3 RECENT 0 UIDNEXT 44 UIDVALIDITY 7)\r\n%s OK done\r\n", tag)
			case "SEARCH":
				_, _ = fmt.Fprintf(conn, "* SEARCH 2 5\r\n%s OK done\r\n", tag)
			case "LOGOUT":
				_, _ = fmt.Fprintf(conn, "* BYE\r\n%s OK done\r\n", tag)
				return
			default:
				_, _ = fmt.Fprintf(conn, "%s OK done\r\n", tag)
			}
		}
	})
	requests := mailTimeline(t, `collectors:
  - name: mail
    request:
      type: imap
      username: monitor
      password_file: PASSWORD
      allow_plaintext: true
      mailboxes: [INBOX, Gone]
      counts: [{name: unseen, search: UNSEEN}]
    transform: {type: jq}
    metrics: [{name: imap_up, expression: 1}]
`, "mail", stub.Addr)
	if got := shownRequests(requests); got != "CONNECT[connection.connect] CAPABILITY LOGIN CAPABILITY STATUS STATUS! EXAMINE SEARCH LOGOUT" {
		t.Errorf("the requests are %s", got)
	}
	if login := requests[2]; strings.Join(login.Headers, " ") != `Imap-Command: LOGIN "monitor" ***` {
		t.Errorf("LOGIN shows %v", login.Headers)
	}
}

// A debug run of a pop3 collector the server refuses ends with its failed
// PASS, the password masked.
func TestAPOP3DebugRunsTimeline(t *testing.T) {
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		reader := bufio.NewReader(conn)
		_, _ = fmt.Fprint(conn, "+OK ready\r\n")
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch verb, _, _ := strings.Cut(strings.TrimSpace(line), " "); verb {
			case "CAPA":
				_, _ = fmt.Fprint(conn, "+OK\r\nUSER\r\n.\r\n")
			case "PASS":
				_, _ = fmt.Fprint(conn, "-ERR [AUTH] no\r\n")
			default:
				_, _ = fmt.Fprint(conn, "+OK\r\n")
			}
		}
	})
	requests := mailTimeline(t, `collectors:
  - name: mail
    request:
      type: pop3
      username: monitor
      password_file: PASSWORD
      allow_plaintext: true
    transform: {type: jq}
    metrics: [{name: pop3_messages, expression: .messages}]
`, "mail", stub.Addr)
	if got := shownRequests(requests); got != "CONNECT[connection.connect] CAPA USER PASS!" {
		t.Errorf("the requests are %s", got)
	}
	if pass := requests[3]; strings.Join(pass.Headers, " ") != "Pop3-Command: PASS ***" {
		t.Errorf("PASS shows %v", pass.Headers)
	}
}
