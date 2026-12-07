//go:build !select_request_types || request_type_jmx

package repository

// jmxCollector is a configuration of one jmx collector, with a comment
// where a row writes a key of its request.
const jmxCollector = `collectors:
  - name: demo
    request:
      type: jmx
      # request
    transform:
      type: jq
    metrics:
      - name: v
        items: .samples[]
        expression: .value
`

// jmxSchemaKeys are the keys of a jmx collector that a schema holds to a
// rule: format, of two values; an entry's mbean, an ObjectName; and its
// attributes, names that are not empty.
func jmxSchemaKeys() []schemaKey {
	request := "      # request\n"
	return []schemaKey{
		{key: "collectors[].request.format", of: "jmx", document: jmxCollector, at: request, setting: "      format: %s\n", valid: "document", invalid: "prometheus", absent: true, empty: true, built: true},
		{key: "collectors[].request.mbeans[].mbean", of: "jmx", document: jmxCollector, at: request, setting: "      mbeans: [{mbean: %s}]\n", valid: "'java.lang:type=*'", invalid: "java.lang", absent: true, built: true},
		{key: "collectors[].request.mbeans[].attributes[]", of: "jmx", document: jmxCollector, at: request, setting: "      mbeans: [{mbean: 'java.lang:type=Memory', attributes: [%s]}]\n", valid: "HeapMemoryUsage", invalid: `""`, absent: true, built: true},
	}
}
