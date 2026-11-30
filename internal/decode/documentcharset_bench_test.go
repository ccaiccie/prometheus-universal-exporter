package decode

import (
	"bytes"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
)

// BenchmarkDocumentCharset measures the search of a head for its
// declaration: a head of a KiB without one, which is read to its end, and
// one whose meta is its first element.
func BenchmarkDocumentCharset(b *testing.B) {
	long := bytes.Repeat([]byte(`<link rel="stylesheet" href="/a.css?v=1" media="screen">`+"\n"), 40)
	short := []byte("<!DOCTYPE html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n<title>Depots</title>\n</head>")
	for name, body := range map[string][]byte{"none": long, "first": short} {
		r := &fetch.HTTPResponse{Body: body}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = documentCharset(r, "html")
			}
		})
	}
}
