//go:build !select_request_types || request_type_solarmanv5

package repository

// solarmanv5Collector is a configuration of one solarmanv5 collector of one
// read, its name on a line of its own and a comment where a row writes
// another key of the read.
const solarmanv5Collector = `collectors:
  - name: demo
    request:
      type: solarmanv5
      read:
        - address: 588
          name: soc
          # read
    transform:
      type: jq
    metrics:
      - name: v
        expression: .soc
`

// solarmanv5SchemaKeys are the keys of a solarmanv5 collector that a schema
// holds to a rule: its reads are modbus's, so a read's name, required and
// of a pattern, and its type, one of a few values, "" the key left out.
func solarmanv5SchemaKeys() []schemaKey {
	rows := []schemaKey{
		{key: "collectors[].request.read[].name", document: solarmanv5Collector, at: "          name: soc\n", setting: "          name: %s\n", valid: "battery_soc", invalid: "1a", built: true},
		{key: "collectors[].request.read[].type", document: solarmanv5Collector, at: "          # read\n", setting: "          type: %s\n", valid: "i16", invalid: "u8", absent: true, empty: true, built: true},
	}
	// Its source of the static target file's discovered_targets.
	return append(rows, sourceRows("solarman_scan", sourceEntry("solarman_scan", "broadcast: 192.168.1.255", "{{address}}"), solarmanv5Collector, schemaKey{key: "wait", at: "          # kind\n", setting: "          wait: %s\n", valid: "1s", invalid: "soon", absent: true})...)
}
