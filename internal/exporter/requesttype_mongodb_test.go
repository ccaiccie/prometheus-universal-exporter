//go:build request_type_mongodb

package exporter

import (
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/mongotest"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil"
)

// A mongodb collector's probe gives the series its jq rules read from the
// document of the server's answers, its connections and each database's
// size, with a label value filled from the probe; the verbose self-metrics
// label the scrape with mongodb://host:port and SERVERSTATUS; and a python
// transform reads the document as data.
func TestAMongoDBCollectorProbe(t *testing.T) {
	s := mongotest.Start(t)
	s.Edit(func(s *mongotest.Server) {
		s.Users = map[string]string{"monitor": "s3cret"}
		s.Databases = []mongotest.Database{{Name: "shop", SizeOnDisk: 4096, Stats: map[string]any{"objects": int64(12)}}}
	})
	password := testutil.WriteFile(t, "password", "s3cret\n")
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: mongo
    request:
      type: mongodb
      username: monitor
      password_file: `+password+`
    transform:
      type: jq
    metrics:
      - name: mongodb_connections
        expression: .server_status.connections.current
        labels:
          - name: cluster
            value: "{{param_cluster}}"
      - name: mongodb_dbstats_objects
        items: .databases[]
        expression: .stats.objects
        labels:
          - name: database
            expression: .name
  - name: version
    request:
      type: mongodb
      username: monitor
      password_file: `+password+`
    transform:
      type: python
      script: |
        metric(name="mongodb_up", type="gauge", value=1 if data["hello"]["isWritablePrimary"] else 0, labels={"version": data["version"]})
    metrics: []
`)
	checkTypeProbe(t, server, typeProbe{
		query:     "/probe?collector=mongo&param_cluster=c1&target=" + s.Addr,
		series:    `mongodb_connections{cluster="c1"} 5` + "\n" + `mongodb_dbstats_objects{database="shop"} 12`,
		refused:   "/probe?collector=mongo&param_cluster=c1&target=mongodb://monitor@" + s.Addr,
		refusedAs: "a target with a user",
		scrape:    `http_exporter_scrapes_total{collector="mongo",http_method="SERVERSTATUS",url="mongodb://` + s.Addr + `"} 1`,
		counted:   []string{`http_exporter_mongodb_commands_total{collector="mongo"}`},
		present:   []string{`http_exporter_mongodb_command_errors_total{collector="mongo"}`},
	})
	checkPythonProbe(t, server, "/probe?collector=version&target="+s.Addr, `mongodb_up{version="7.0.14"} 1`)
}
