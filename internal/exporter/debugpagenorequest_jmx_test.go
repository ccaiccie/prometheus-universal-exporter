//go:build request_type_jmx

package exporter

import "testing"

// A jmx playground reads a pasted answer, the JSON document the exporter
// makes of an agent's answer, and sends no request: one sent through its
// proxy would connect to it.
func TestAJMXPlaygroundMakesNoRequest(t *testing.T) {
	requirePlaygroundMakesNoRequest(t, playgroundCase{
		collector: func(name, addr string, source bool) string {
			proxy := ", proxy_url: 'http://" + addr + "'"
			if source {
				proxy = ""
			}
			return "name: " + name + "\nrequest: {type: jmx" + proxy + "}\ntransform: {type: jq}\nmetrics: [{name: jvm_threads, items: '.samples[]', expression: .value}]\n"
		},
		target: func(addr string) string { return "http://" + addr },
		body:   `{"samples": [{"attribute": "ThreadCount", "value": 21}]}`, series: "jvm_threads 21\n",
	})
	requirePlaygroundRefusesFiles(t, "jmx")
}
