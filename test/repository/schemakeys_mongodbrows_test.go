//go:build !select_request_types || request_type_mongodb

package repository

// mongodbCollector is a configuration of one mongodb collector with its
// account, with a comment where a row writes a key of its request.
const mongodbCollector = `collectors:
  - name: demo
    request:
      type: mongodb
      username: monitor
      password_file: /etc/exporter/mongodb-password
      # request
    transform:
      type: jq
    metrics:
      - name: v
        expression: .server_status.connections.current
`

// mongodbSchemaKeys are the keys of a mongodb collector that a schema holds
// to a rule: auth_mechanism, of two values; auth_source, a database's name;
// databases, regular expressions of 1 to 1000 bytes; and compression, of
// two values.
func mongodbSchemaKeys() []schemaKey {
	request := "      # request\n"
	return []schemaKey{
		{key: "collectors[].request.auth_mechanism", of: "mongodb", document: mongodbCollector, at: request, setting: "      auth_mechanism: %s\n", valid: "SCRAM-SHA-1", invalid: "PLAIN", absent: true, empty: true, built: true},
		{key: "collectors[].request.auth_source", of: "mongodb", document: mongodbCollector, at: request, setting: "      auth_source: %s\n", valid: "metrics", invalid: "app.users", absent: true, empty: true, built: true},
		{key: "collectors[].request.compression", of: "mongodb", document: mongodbCollector, at: request, setting: "      compression: %s\n", valid: "zlib", invalid: "snappy", absent: true, empty: true, built: true},
		{key: "collectors[].request.databases[]", of: "mongodb", document: mongodbCollector, at: request, setting: "      databases: [%s]\n", valid: "app_.*", invalid: `""`, absent: true, built: true},
	}
}
