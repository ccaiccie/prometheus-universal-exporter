//go:build request_type_gcpmonitoring

package repository

import "testing"

// The keys of a gcpmonitoring collector get one verdict from the schema and the
// exporter, left out, written "", written well and written badly.
func TestSchemaAndExporterAgreeOnGCPMonitoringKeysWrittenEmpty(t *testing.T) {
	checkSchemaKeys(t, gcpmonitoringSchemaKeys())
}
