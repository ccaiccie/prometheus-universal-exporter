//go:build !select_request_types || request_type_chrony

package repository

// chronyCollector is a configuration of one chrony collector, with a
// comment where a row writes a key of its request.
const chronyCollector = `collectors:
  - name: demo
    request:
      type: chrony
      # request
    transform:
      type: jq
    metrics:
      - name: v
        expression: .tracking.stratum
`

// chronySchemaKeys are the keys of a chrony collector that a schema holds to
// a rule: reports, a list of four values.
func chronySchemaKeys() []schemaKey {
	return []schemaKey{
		{key: "collectors[].request.reports[]", of: "chrony", document: chronyCollector, at: "      # request\n", setting: "      reports: [%s]\n", valid: "sources", invalid: "clients", absent: true, built: true},
	}
}
