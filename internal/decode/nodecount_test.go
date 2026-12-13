package decode

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// limits.max_document_nodes fails a document of more values than it allows,
// as a limit, whichever decoder read it: the json decoder as it reads,
// json, a body taken for JSON by its content and ndjson; the others once
// they parsed it. A document of as many values as the limit decodes, and
// without the limit any size does.
func TestTheDocumentNodesAreBounded(t *testing.T) {
	for _, tc := range []struct {
		decoder, body string
		nodes         int
	}{
		// An array and its three items.
		{"json", `[[],{},1]`, 4},
		{"auto", `[[],{},1]`, 4},
		{"ndjson", "[1]\n[2]\n", 4},
		// A mapping, its key's sequence and the two items.
		{"yaml", "a: [1, 2]\n", 4},
		// The document, the declaration the parser gives it and its
		// version, the root, its attribute and two children, each with its
		// text.
		{"xml", `<r a="1"><v>1</v><v>2</v></r>`, 9},
		// The document, html, head, body and its p with its text.
		{"html", `<html><body><p>x</p></body></html>`, 6},
		// A row of two cells: the header's names are not counted.
		{"csv", "a,b\n1,2\n3,4\n", 4},
	} {
		decode := func(limit int) error {
			c := &model.Collector{Name: "nodes", Decoder: model.DecoderConfig{Type: tc.decoder}, Limits: model.Limits{MaxDocumentNodes: limit}}
			r := &fetch.HTTPResponse{Body: []byte(tc.body), Headers: http.Header{}}
			_, err := Decode(r, c)
			return err
		}
		if err := decode(tc.nodes); err != nil {
			t.Errorf("%s at its %d values: %v", tc.decoder, tc.nodes, err)
		}
		if err := decode(0); err != nil {
			t.Errorf("%s without a limit: %v", tc.decoder, err)
		}
		err := decode(tc.nodes - 1)
		if err == nil || !errors.Is(err, model.ErrLimitExceeded) || !strings.Contains(err.Error(), "the document holds more than "+strconv.Itoa(tc.nodes-1)+" values, its limits.max_document_nodes") {
			t.Errorf("%s past its limit: %v", tc.decoder, err)
		}
	}
}

// The json decoder stops at the first value past the limit, before it makes
// it: a body of a hundred thousand empty arrays refused at ten allocates
// little more than the error, where decoding it whole makes every array.
func TestTheJSONDecoderStopsAtTheNodeLimit(t *testing.T) {
	body := []byte("[" + strings.TrimSuffix(strings.Repeat("[],", 100000), ",") + "]")
	var err error
	alloctest.BytesAtMost(1, 64<<10, func() { _, err = decodeJSON(body, 10) })
	if !errors.Is(err, model.ErrLimitExceeded) {
		t.Fatalf("err = %v", err)
	}
}

// What a decoder reads with a bound of its own, or nothing to bound, is not
// counted against limits.max_document_nodes: a sql collector's rows, the
// fields of a binary layout, Graphite's series, a Prometheus exposition and
// text, however many values they hold.
func TestWhatIsNotADocumentIsNotCounted(t *testing.T) {
	rows := []any{map[string]any{"a": 1, "b": 2}, map[string]any{"a": 3, "b": 4}}
	for _, d := range []*Decoded{
		{Kind: KindRows, Data: rows},
		{Kind: KindRows, Data: map[string]any{"first": rows}},
		{Kind: "binary", Data: map[string]any{"a": 1, "b": 2, "c": 3}},
		{Kind: "graphite", Data: map[string]any{"series": []any{map[string]any{"target": "a", "datapoints": []any{[]any{1.0, 2.0}}}}}},
		{Kind: "text", Data: "a\nb\n"},
		{Kind: "prometheus", Data: model.MetricSet{Metrics: []model.Metric{{Name: "a"}, {Name: "b"}}}},
	} {
		if err := countNodes(d, 1); err != nil {
			t.Errorf("%s is counted: %v", d.Kind, err)
		}
	}
}
