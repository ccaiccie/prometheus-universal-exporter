//go:build request_type_gnmi

package exporter

import "testing"

// A gnmi playground reads a pasted document of updates and makes no Get.
func TestAGNMIPlaygroundMakesNoRequest(t *testing.T) {
	requirePlaygroundMakesNoRequest(t, playgroundCase{
		collector: func(name, _ string, _ bool) string {
			return "name: " + name + "\nrequest: {type: gnmi, paths: [/interfaces]}\ntransform: {type: jq}\nmetrics: [{name: interface_mtu, expression: '.updates[0].value'}]\n"
		},
		target: func(addr string) string { return addr },
		body:   `{"updates": [{"path": "/interfaces/interface[name=eth0]/state/mtu", "name": "mtu", "value": 9000}]}`, series: "interface_mtu 9000\n",
	})
	requirePlaygroundRefusesFiles(t, "gnmi")
}
