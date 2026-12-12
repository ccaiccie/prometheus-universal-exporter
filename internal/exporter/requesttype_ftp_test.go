//go:build request_type_ftp

package exporter

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// An ftp collector's probe gives the series its rules read from the file,
// decoded as its extension says, the file named by the probe; the verbose
// self-metrics label the scrape with the file's URL and RETR; a path
// parameter that leads outside request.root is answered 400.
func TestAnFTPCollectorProbe(t *testing.T) {
	stub := testutil.NewTCPStub(t, func(conn net.Conn) {
		reader := bufio.NewReader(conn)
		say := func(text string) { _, _ = fmt.Fprint(conn, text+"\r\n") }
		say("220 ready")
		var data net.Listener
		defer func() {
			if data != nil {
				_ = data.Close()
			}
		}()
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch verb, arg, _ := strings.Cut(strings.TrimSpace(line), " "); verb {
			case "USER":
				say("230 welcome")
			case "TYPE":
				say("200 binary")
			case "EPSV":
				var listen net.ListenConfig
				if data, err = listen.Listen(context.Background(), "tcp", "127.0.0.1:0"); err != nil {
					return
				}
				say(fmt.Sprintf("229 Entering Extended Passive Mode (|||%d|)", data.Addr().(*net.TCPAddr).Port))
			case "RETR":
				if arg != "/exports/berlin/queue.json" {
					say("550 no such file")
					continue
				}
				say("150 here it comes")
				transfer, err := data.Accept()
				if err != nil {
					return
				}
				_, _ = fmt.Fprint(transfer, `{"depth": 12}`)
				_ = transfer.Close()
				say("226 done")
			case "QUIT":
				say("221 bye")
				return
			default:
				say("502 not implemented")
			}
		}
	})
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: drop
    request:
      type: ftp
      root: /exports
      path: "{{param_site}}/queue.json"
    transform:
      type: jq
    metrics:
      - name: queue_depth
        expression: .depth
        labels:
          - name: site
            value: "{{param_site}}"
  - name: droppy
    request:
      type: ftp
      root: /exports
      path: berlin/queue.json
    transform:
      type: python
      script: |
        metric(name="queue_depth_doubled", type="gauge", value=data["depth"] * 2)
    metrics: []
`)
	checkTypeProbe(t, server, typeProbe{
		query:     "/probe?collector=drop&param_site=berlin&target=" + stub.Addr,
		series:    `queue_depth{site="berlin"} 12`,
		refused:   "/probe?collector=drop&path=../etc/passwd&target=" + stub.Addr,
		refusedAs: "a path outside the root",
		scrape:    `http_exporter_scrapes_total{collector="drop",http_method="RETR",url="ftp://` + stub.Addr + `/exports/{{param_site}}/queue.json"} 1`,
		counted:   []string{`http_exporter_ftp_files_read_total{collector="drop"}`, `http_exporter_ftp_bytes_read_total{collector="drop"}`},
	})
	// A python transform reads the file, decoded, as data.
	checkPythonProbe(t, server, "/probe?collector=droppy&target="+stub.Addr, "queue_depth_doubled 24")
}
