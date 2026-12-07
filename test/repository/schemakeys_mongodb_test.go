//go:build request_type_mongodb

package repository

import "testing"

// The keys of a mongodb collector get one verdict from the schema and the
// exporter, left out, written "", written well and written badly.
func TestSchemaAndExporterAgreeOnMongoDBKeysWrittenEmpty(t *testing.T) {
	checkSchemaKeys(t, mongodbSchemaKeys())
}
