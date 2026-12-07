//go:build request_type_jmx

package exporter

import "testing"

// A jmx playground reads a pasted answer, the JSON document the exporter
// makes of an agent's answer or, with format jmx_exporter, its Prometheus
// text, and sends no request: one sent through its proxy would connect to
// it.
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
	// One of format jmx_exporter reads the Prometheus text it is answered
	// with, as its hint says.
	requirePlaygroundMakesNoRequest(t, playgroundCase{
		collector: func(name, addr string, source bool) string {
			proxy := ", proxy_url: 'http://" + addr + "'"
			if source {
				proxy = ""
			}
			return "name: " + name + "\nrequest: {type: jmx, format: jmx_exporter" + proxy + "}\ntransform: {type: prometheus}\n"
		},
		target: func(addr string) string { return "http://" + addr },
		body:   "# TYPE java_lang_Threading_ThreadCount untyped\njava_lang_Threading_ThreadCount 21\n", series: "java_lang_Threading_ThreadCount 21\n",
	})
	requirePlaygroundRefusesFiles(t, "jmx")
}
