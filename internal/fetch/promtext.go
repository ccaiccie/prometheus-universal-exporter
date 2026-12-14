package fetch

import (
	"bytes"
	"strconv"
	"strings"
)

// PromText is Prometheus text, version 0.0.4, as a request type writes the
// samples it makes when its answer is for the prometheus decoder and
// transform (jmx's jmx_exporter, gcpmonitoring's stackdriver_exporter and
// prometheus formats), so each escapes and writes a value alike. Its
// caller writes each family's samples together, and only names and label
// names Prometheus text can hold.
type PromText struct{ b bytes.Buffer }

// PromTextContentType is the Content-Type of an answer of PromText.
const PromTextContentType = "text/plain; version=0.0.4; charset=utf-8"

// Label is a sample's label.
type Label struct{ Name, Value string }

var (
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	valueEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
)

// Comment writes a comment line, which the decoders pass over. A line feed
// in text, which may come from the target's answer, is escaped as in help,
// so that it cannot end the comment and begin a sample.
func (t *PromText) Comment(text string) { t.line("# ", helpEscaper.Replace(text)) }

// line writes parts and a line feed.
func (t *PromText) line(parts ...string) {
	for _, p := range parts {
		t.b.WriteString(p)
	}
	t.b.WriteByte('\n')
}

// Bytes is the text written.
func (t *PromText) Bytes() []byte { return t.b.Bytes() }

// Family writes a family's HELP line, when help is not empty, and its TYPE
// line.
func (t *PromText) Family(name, help, typ string) {
	if help != "" {
		t.line("# HELP ", name, " ", helpEscaper.Replace(help))
	}
	t.line("# TYPE ", name, " ", typ)
}

// Sample writes a sample: its name, its labels, without braces when it has
// none, its value (PromValue) and, when ms is not 0, its timestamp in
// milliseconds.
func (t *PromText) Sample(name string, labels []Label, value float64, ms int64) {
	t.b.WriteString(name)
	if len(labels) > 0 {
		t.b.WriteByte('{')
		for i, l := range labels {
			if i > 0 {
				t.b.WriteByte(',')
			}
			t.b.WriteString(l.Name)
			t.b.WriteString(`="`)
			t.b.WriteString(valueEscaper.Replace(l.Value))
			t.b.WriteByte('"')
		}
		t.b.WriteByte('}')
	}
	t.b.WriteByte(' ')
	t.b.WriteString(PromValue(value))
	if ms != 0 {
		t.b.WriteByte(' ')
		t.b.WriteString(strconv.FormatInt(ms, 10))
	}
	t.b.WriteByte('\n')
}

// PromValue is a value as Prometheus text writes it: a number in its
// shortest form, or NaN, +Inf and -Inf, as strconv writes them too.
func PromValue(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
