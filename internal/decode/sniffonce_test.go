package decode

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/testutil/alloctest"
)

// A response whose decoder is chosen from its content was read twice when it
// was JSON: the detection parsed it with encoding/json to see whether it is
// JSON, threw the result away, and the json decoder then read it. The
// detection now reads it with the json decoder and Decode returns what that
// made (detectFormatKeeping, sniffJSON). The detection as it was is kept
// here as the oracle, and these tests compare the two: every body is taken
// for what it was taken for, decoded to what it was decoded to, and refused
// with the words it was refused with.

// sniffResponse is a response of body under contentType, which is no header
// at all when it is empty.
func sniffResponse(body []byte, contentType string) *fetch.HTTPResponse {
	headers := http.Header{}
	if contentType != "" {
		headers.Set("Content-Type", contentType)
	}
	return &fetch.HTTPResponse{StatusCode: 200, Body: append([]byte(nil), body...), Headers: headers}
}

// The words of what is refused are the words it was refused with, and what
// the detection takes for JSON is what it took for JSON: a body with a
// number no float64 holds is text, as it was, and JSON when the collector
// or the Content-Type says it is.
func TestDetectionTakesForJSONWhatItTook(t *testing.T) {
	jq := &model.Collector{Request: model.RequestConfig{Type: fetch.RequestTypeHTTP}, Transform: model.TransformConfig{Type: "jq"}}
	for _, tc := range []struct {
		body, contentType, kind, failure string
	}{
		{`{"v":1}`, "", "json", ""},
		{` {"v":1} `, "text/plain", "json", ""},
		{`{"v":1e400}`, "", "text", ""},
		{`{"v":1e400}`, "application/json", "json", ""},
		{`{"v":` + strings.Repeat("9", 400) + `}`, "text/plain", "text", ""},
		{`{"v":1} {"v":2}`, "", "text", ""},
		{`{"v":1`, "", "text", ""},
		{`{"v":1`, "application/json", "", "JSON decode: unexpected EOF"},
		{"\f" + `{"v":1}`, "", "", `JSON decode: invalid character '\f' looking for beginning of value, at line 1, column 1`},
		{`{"v":1}` + "\u00a0", "", "", "JSON decode: trailing data after the JSON value (for NDJSON, one value on each line, set decoder.type: ndjson)"},
		{`[1]` + "\v", "application/octet-stream", "", "JSON decode: trailing data after the JSON value (for NDJSON, one value on each line, set decoder.type: ndjson)"},
	} {
		d, err := Decode(sniffResponse([]byte(tc.body), tc.contentType), jq)
		switch {
		case tc.failure != "":
			if err == nil || err.Error() != tc.failure {
				t.Errorf("%q under %q: error %v, want %s", tc.body, tc.contentType, err, tc.failure)
			}
		case err != nil || d.Kind != tc.kind:
			t.Errorf("%q under %q: %v, error %v, want decoder %s", tc.body, tc.contentType, d, err, tc.kind)
		}
	}
	// What was kept of the detection is the value the decoder makes.
	d, err := Decode(sniffResponse([]byte(` {"v":[1,2.5,"a",null,true,12345678901234567890]} `), ""), jq)
	if err != nil {
		t.Fatal(err)
	}
	want, err := decodeJSON([]byte(`{"v":[1,2.5,"a",null,true,12345678901234567890]}`), 0)
	if err != nil {
		t.Fatal(err)
	}
	if diff := sameJSON(want, d.Data, "$"); diff != "" || string(d.Raw) != ` {"v":[1,2.5,"a",null,true,12345678901234567890]} ` {
		t.Fatalf("%s; body %q", diff, d.Raw)
	}
}

// A JSON body is read once, whatever chose its decoder: detected from its
// content, under no Content-Type or under one that says nothing, it costs
// the allocations it costs a collector whose decoder is json, and a few for
// what the detection keeps. Read by encoding/json first, to see whether it is
// JSON, it cost 46 allocations for each of these items where it now costs
// 10. Under the race detector the body is of a hundred items and not a
// thousand, which a second reading would still cost thousands of
// allocations and not the few allowed.
func TestDetectedJSONIsReadOnce(t *testing.T) {
	items := alloctest.UnlessRaced(1000, 100)
	var body strings.Builder
	body.WriteString(`{"items":[`)
	for i := range items {
		if i > 0 {
			body.WriteString(",")
		}
		fmt.Fprintf(&body, `{"id":"item-%d","region":"eu-%d","kind":"k%d","value":%d,"size":%d,"extra":{"a":1,"b":"two","c":[1,2,3]}}`, i, i%7, i%3, i, i*1024)
	}
	body.WriteString("]}")
	named := allocationsFor(t, model.Collector{Decoder: model.DecoderConfig{Type: "json"}}, "application/json", body.String(), 1)
	for _, contentType := range []string{"", "text/plain", "application/octet-stream"} {
		for _, decoder := range []string{"", "auto"} {
			detected := allocationsFor(t, model.Collector{Decoder: model.DecoderConfig{Type: decoder}, Transform: model.TransformConfig{Type: "jq"}}, contentType, body.String(), 1)
			if detected > named+8 {
				t.Errorf("under %q, decoder %q: %.0f allocations, and %.0f with the decoder json: the body is read more than once", contentType, decoder, detected, named)
			}
		}
	}
}
