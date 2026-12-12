//go:build request_type_jmx

package exporter

import (
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/jolokiatest"
)

// A jmx collector's probe gives the series its jq rules read from the
// document of the MBeans its agent answered, a sample of each with a label
// value filled from the probe; the verbose self-metrics label the scrape
// with the agent's URL and POST; one of request.format jmx_exporter passes
// jmx_exporter's names on through a prometheus transform; and a python
// transform reads the document as data.
func TestAJMXCollectorProbe(t *testing.T) {
	agent := jolokiatest.Start(t)
	agent.Edit(func(a *jolokiatest.Agent) {
		a.MBeans = map[string]map[string]any{
			"java.lang:type=Memory": {"HeapMemoryUsage": map[string]any{"used": 1000, "max": 4000}},
			"kafka.server:type=BrokerTopicMetrics,name=MessagesInPerSec": {"Count": 1500},
		}
	})
	server := labelServer(t, `web:
  self_metrics:
    groups: {details: true, python: true, histograms: true, answers: true, per_request: true}
collectors:
  - name: jvm
    request:
      type: jmx
      mbeans:
        - mbean: java.lang:type=Memory
    transform:
      type: jq
    metrics:
      - name: jvm_memory_heap_used_bytes
        items: .samples[] | select(.attribute == "HeapMemoryUsage" and .path == ["used"])
        expression: .value
        labels:
          - name: cluster
            value: "{{param_cluster}}"
  - name: kafka
    request:
      type: jmx
      format: jmx_exporter
      mbeans:
        - mbean: kafka.server:type=BrokerTopicMetrics,*
    transform:
      type: prometheus
  - name: agent
    request:
      type: jmx
      mbeans:
        - mbean: java.lang:type=Memory
    transform:
      type: python
      script: |
        metric(name="jolokia_up", type="gauge", value=1, labels={"agent": data["agent"]["agent"]})
    metrics: []
`)
	checkTypeProbe(t, server, typeProbe{
		query:     "/probe?collector=jvm&param_cluster=c1&target=" + agent.URL,
		series:    `jvm_memory_heap_used_bytes{cluster="c1"} 1000`,
		refused:   "/probe?collector=jvm&param_cluster=c1&target=" + agent.URL + "%00",
		refusedAs: "a target with a control character",
		scrape:    `http_exporter_scrapes_total{collector="jvm",http_method="POST",url="` + agent.URL + `/jolokia/"} 1`,
		counted:   []string{`http_exporter_jmx_mbeans_read_total{collector="jvm"}`, `http_exporter_jmx_responses_total{class="2xx",collector="jvm"}`},
		present:   []string{`http_exporter_jmx_unread_attributes_total{collector="jvm"}`},
	})
	if recorder := probeOnce(t, server, "/probe?collector=kafka&target="+agent.URL, nil); recorder.Code != http.StatusOK || strings.Join(seriesLines(recorder.Body.String()), "\n") != `kafka_server_BrokerTopicMetrics_Count{name="MessagesInPerSec"} 1500` {
		t.Errorf("jmx_exporter: %d\n%s", recorder.Code, recorder.Body)
	}
	checkPythonProbe(t, server, "/probe?collector=agent&target="+agent.URL, `jolokia_up{agent="2.1.2"} 1`)
}
