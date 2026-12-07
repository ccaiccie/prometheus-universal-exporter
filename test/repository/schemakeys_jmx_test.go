//go:build request_type_jmx

package repository

import "testing"

// The keys of a jmx collector get one verdict from the schema and the
// exporter, left out, written "", written well and written badly.
func TestSchemaAndExporterAgreeOnJMXKeysWrittenEmpty(t *testing.T) {
	checkSchemaKeys(t, jmxSchemaKeys())
}
