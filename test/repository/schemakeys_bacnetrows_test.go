//go:build !select_request_types || request_type_bacnet

package repository

// bacnetCollector is a configuration of one bacnet collector of one point,
// its keys on lines of their own and a comment where a row writes another.
const bacnetCollector = `collectors:
  - name: demo
    request:
      type: bacnet
      points:
        - name: temp
          object: analog-input:3
          # point
    transform:
      type: jq
    metrics:
      - name: t
        expression: .temp
`

// bacnetSchemaKeys are the keys of a bacnet collector that a schema holds to
// a rule: a point's name, its object, type:instance, and its property, a
// name or a number, "" the key left out.
func bacnetSchemaKeys() []schemaKey {
	rows := []schemaKey{
		{key: "collectors[].request.points[].name", document: bacnetCollector, at: "        - name: temp\n", setting: "        - name: %s\n", valid: "supply_temp", invalid: "1a", built: true},
		{key: "collectors[].request.points[].object", document: bacnetCollector, at: "          object: analog-input:3\n", setting: "          object: %s\n", valid: "binary-value:12", invalid: "analog-input", built: true},
		{key: "collectors[].request.points[].property", document: bacnetCollector, at: "          # point\n", setting: "          property: %s\n", valid: "status-flags", invalid: "Present Value", absent: true, empty: true, built: true},
	}
	// Its source of the static target file's discovered_targets.
	return append(rows, sourceRows("bacnet_who_is", sourceEntry("bacnet_who_is", "broadcast: 10.0.0.255", "{{address}}"), bacnetCollector, schemaKey{key: "wait", at: "          # kind\n", setting: "          wait: %s\n", valid: "1s", invalid: "soon", absent: true})...)
}
