//go:build request_type_chrony

package exporter

import "testing"

// A chrony playground reads a pasted document of reports and sends chronyd
// no command.
func TestAChronyPlaygroundMakesNoRequest(t *testing.T) {
	requirePlaygroundMakesNoRequest(t, playgroundCase{
		collector: func(name, _ string, _ bool) string {
			return "name: " + name + "\nrequest: {type: chrony}\ntransform: {type: jq}\nmetrics: [{name: chrony_tracking_stratum, expression: .tracking.stratum}]\n"
		},
		target: func(addr string) string { return addr },
		body:   `{"tracking": {"stratum": 3}}`, series: "chrony_tracking_stratum 3\n",
	})
	requirePlaygroundRefusesFiles(t, "chrony")
}
