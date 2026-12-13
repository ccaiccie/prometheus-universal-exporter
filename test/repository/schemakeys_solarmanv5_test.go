//go:build request_type_solarmanv5

package repository

import "testing"

// The keys of a solarmanv5 collector get one verdict from the schema and the
// exporter, left out, written "", written well and written badly.
func TestSchemaAndExporterAgreeOnSolarmanV5KeysWrittenEmpty(t *testing.T) {
	checkSchemaKeys(t, solarmanv5SchemaKeys())
}
