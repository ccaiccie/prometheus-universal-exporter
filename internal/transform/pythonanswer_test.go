package transform

import (
	"testing"
)

// A worker's answer is read by readPythonAnswer (pythonanswer.go) rather
// than by encoding/json into maps.

// What readPythonAnswer does not read it says it does not, and what it reads
// it reads without encoding/json: every answer a worker writes of metrics
// that metric(...) appended.
func TestPythonAnswerOfAWorkerIsReadWithoutEncodingJSON(t *testing.T) {
	for line, want := range map[string]bool{
		`{"ok": true, "log": "", "metrics": []}`: true,
		`{"ok": true, "log": "x", "metrics": [{"name": "a", "type": "gauge", "value": 1.0, "labels": {"k": "v", "n": null}, "help": "", "timestamp": 17}]}`: true,
		`{"ok": true, "log": "", "metrics": [{"name": "a", "value": "5"}]}`:                                                                                 true,
		`{"ok": true, "log": "", "data": {"a": [1, 2.5, "x", null]}}`:                                                                                       true,
		`{"ok": false, "error": "no"}`:                           true,
		`{"ok": true, "log": "", "metrics": [], "extra": 1}`:     false,
		`{"ok": true, "ok": true}`:                               false,
		`{"OK": true}`:                                           false,
		`{"ok": true, "metrics": [{"name": "a", "value": 1}]} x`: false,
		`{"ok": true, "metrics": [{"name": "a", "value": 1}`:     false,
		`{"ok": true, "metrics": [{"name": "a", "value": 01}]}`:  false,
		`{"ok": true, "data": [1,]}`:                             false,
		`{}`:                                                     false,
		``:                                                       false,
	} {
		out, read := readPythonAnswer([]byte(line))
		if read != want {
			t.Errorf("%s: read %v, want %v", line, read, want)
		}
		if read && out.Metrics != nil {
			t.Errorf("%s: read into %d maps", line, len(out.Metrics))
		}
	}
}
