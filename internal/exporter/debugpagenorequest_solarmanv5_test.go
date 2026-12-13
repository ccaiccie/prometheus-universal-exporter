//go:build request_type_solarmanv5

package exporter

import "testing"

// A solarmanv5 playground reads a pasted document of values and asks no
// logger.
func TestASolarmanV5PlaygroundMakesNoRequest(t *testing.T) {
	requirePlaygroundMakesNoRequest(t, playgroundCase{
		collector: func(name, _ string, _ bool) string {
			return "name: " + name + "\nrequest: {type: solarmanv5, read: [{name: soc, address: 588}]}\ntransform: {type: jq}\nmetrics: [{name: battery_soc, expression: .soc}]\n"
		},
		target: func(addr string) string { return addr + "/2712345678" },
		body:   `{"soc": 87}`, series: "battery_soc 87\n",
	})
	requirePlaygroundRefusesFiles(t, "solarmanv5")
}
