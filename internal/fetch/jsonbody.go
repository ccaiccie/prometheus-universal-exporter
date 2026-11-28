package fetch

import (
	"net/http"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// JSONBody is the answer of a request type whose document is body, already
// JSON: status 200 with no status line of its own, for c's request of target
// that began at start.
func JSONBody(body []byte, target string, c *model.Collector, start time.Time) *HTTPResponse {
	return &HTTPResponse{
		StatusCode: http.StatusOK,
		NoStatus:   true,
		Headers:    http.Header{"Content-Type": {"application/json"}},
		Body:       body,
		Target:     target,
		Collector:  c.Name,
		Duration:   time.Since(start),
	}
}
