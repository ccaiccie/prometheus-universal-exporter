//go:build request_type_mongodb

package exporter

import "testing"

// A mongodb playground reads a pasted answer, the JSON document the
// exporter makes of a server's answers, and connects to no server; it needs
// no password, whose file it may not name.
func TestAMongoDBPlaygroundMakesNoRequest(t *testing.T) {
	requirePlaygroundMakesNoRequest(t, playgroundCase{
		collector: func(name, _ string, source bool) string {
			files := ""
			if source {
				files = ", username: monitor, password_file: /nonexistent/password"
			}
			return "name: " + name + "\nrequest: {type: mongodb" + files + "}\ntransform: {type: jq}\nmetrics: [{name: mongodb_connections, expression: .server_status.connections.current}]\n"
		},
		target: func(addr string) string { return addr },
		body:   `{"server_status": {"connections": {"current": 5}}}`, series: "mongodb_connections 5\n",
	})
	requirePlaygroundRefusesFiles(t, "mongodb")
}
