//go:build request_type_gnmi

package repository

import "testing"

// The keys of a gnmi collector get one verdict from the schema and the
// exporter, left out, written "", written well and written badly.
func TestSchemaAndExporterAgreeOnGNMIKeysWrittenEmpty(t *testing.T) {
	checkSchemaKeys(t, gnmiSchemaKeys())
}
