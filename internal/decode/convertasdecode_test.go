package decode

import (
	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// convertAsDecodeDoes is what Decode does to a response before it decodes
// it. It returns the decoder.
func convertAsDecodeDoes(r *fetch.HTTPResponse, c *model.Collector) (string, error) {
	named, err := convertToUTF8(r, c)
	if err != nil {
		return "", err
	}
	kind := c.Decoder.Type
	if kind == "" || kind == "auto" {
		kind = detectFormat(r)
	}
	if !named {
		if err := convertFromDocument(r, kind); err != nil {
			return "", err
		}
	}
	return kind, nil
}
