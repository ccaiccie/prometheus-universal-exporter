package fetch

import (
	"encoding/json"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// AnswerJSON is the answer of a request type that reports what it found as a
// JSON document: doc written as JSON, as jsonBody answers it.
func AnswerJSON(doc any, target string, c *model.Collector, start time.Time) (*HTTPResponse, error) {
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return jsonBody(body, target, c, start), nil
}
