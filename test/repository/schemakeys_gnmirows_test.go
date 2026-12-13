//go:build !select_request_types || request_type_gnmi

package repository

// gnmiCollector is a configuration of one gnmi collector, its paths on a
// line of their own and a comment where a row writes another key of its
// request.
const gnmiCollector = `collectors:
  - name: demo
    request:
      type: gnmi
      paths: [/interfaces]
      # request
    transform:
      type: jq
    metrics:
      - name: v
        expression: .updates | length
`

// gnmiSchemaKeys are the keys of a gnmi collector that a schema holds to a
// rule: a path, which begins with / or an origin and /; the prefix, a path
// or ""; and the encoding and the data type, each of a few values in lower
// case, "" the key left out.
func gnmiSchemaKeys() []schemaKey {
	request := "      # request\n"
	return []schemaKey{
		{key: "collectors[].request.paths[]", of: "gnmi", document: gnmiCollector, at: "      paths: [/interfaces]\n", setting: "      paths: [%s]\n", valid: "openconfig:/interfaces", invalid: "interfaces", built: true},
		{key: "collectors[].request.prefix", of: "gnmi", document: gnmiCollector, at: request, setting: "      prefix: %s\n", valid: "/network-instances", invalid: "interfaces", absent: true, empty: true, built: true},
		{key: "collectors[].request.encoding", of: "gnmi", document: gnmiCollector, at: request, setting: "      encoding: %s\n", valid: "proto", invalid: "JSON", absent: true, empty: true, built: true},
		{key: "collectors[].request.data_type", of: "gnmi", document: gnmiCollector, at: request, setting: "      data_type: %s\n", valid: "state", invalid: "running", absent: true, empty: true, built: true},
	}
}
