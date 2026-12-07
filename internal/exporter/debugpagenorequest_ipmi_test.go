//go:build request_type_ipmi

package exporter

import "testing"

// An ipmi playground reads a pasted answer, the JSON document the exporter
// makes of a BMC's answers, and sends no BMC a datagram; it needs neither
// the password nor the BMC key, whose files it may not name.
func TestAnIPMIPlaygroundMakesNoRequest(t *testing.T) {
	requirePlaygroundMakesNoRequest(t, playgroundCase{
		collector: func(name, _ string, source bool) string {
			files := ""
			if source {
				files = ", password_file: /nonexistent/password, kg_file: /nonexistent/kg"
			}
			return "name: " + name + "\nrequest: {type: ipmi, username: monitor" + files + "}\ntransform: {type: jq}\nmetrics: [{name: ipmi_chassis_power_on, expression: .chassis.power_on}]\n"
		},
		target: func(addr string) string { return addr },
		body:   `{"chassis": {"power_on": true}}`, series: "ipmi_chassis_power_on 1\n",
	})
	requirePlaygroundRefusesFiles(t, "ipmi")
}
