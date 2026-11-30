package config

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The files a refused reload is tried again for now include the files a
// .proto file imports (importedFiles). These tests hold what that left as it
// was: the files a configuration names, the files watched for a
// configuration with no .proto files to compile, and the words of
// retried_when.

// generatedConfig is a configuration whose blocks that name files are on or
// off, with files that are there or not, and whose collectors are of the
// types that compile no .proto file: http, localfile and graphite ones, grpc
// ones that read a descriptor set, ask the reflection service or call the
// health service, and grpc ones that name .proto files without descriptors:
// proto, which compile none.
func generatedConfig(r *rand.Rand, dir string) *model.Config {
	file := func() string {
		switch r.IntN(4) {
		case 0:
			return ""
		case 1:
			return dir + "/absent-" + strconv.Itoa(r.IntN(3))
		}
		return dir + "/present-" + strconv.Itoa(r.IntN(3))
	}
	c := &model.Config{}
	c.OTLP.Enabled = r.IntN(2) == 0
	c.OTLP.TLS = model.TLSConfig{CAFile: file(), CertFile: file(), KeyFile: file()}
	if r.IntN(3) > 0 {
		c.Web.BasicAuth = &model.ExporterBasicAuth{Enabled: r.IntN(2) == 0, UsernameFile: file(), PasswordFile: file()}
	}
	for i := range r.IntN(4) {
		collector := model.Collector{Name: fmt.Sprint("c", i)}
		switch r.IntN(7) {
		case 0:
			collector.Request = model.RequestConfig{Type: "http", BearerTokenFile: file(), TLS: model.TLSConfig{CAFile: file()}}
		case 1:
			collector.Request = model.RequestConfig{Type: "localfile"}
		case 2:
			collector.Request = model.RequestConfig{Type: "graphite"}
		case 3:
			collector.Request = model.RequestConfig{Type: "grpc"}
			setOwnKey(&collector, "descriptors", "protoset")
			setOwnKey(&collector, "protoset_file", file())
		case 4:
			collector.Request = model.RequestConfig{Type: "grpc"}
			setOwnKey(&collector, "descriptors", "reflection")
		case 5:
			collector.Request = model.RequestConfig{Type: "grpc"}
		case 6:
			// Without descriptors: proto, the .proto files are named and
			// compiled by none (fetch.ReadFiles).
			collector.Request = model.RequestConfig{Type: "grpc"}
			setOwnKey(&collector, "proto_files", []string{file(), file()})
			setOwnKey(&collector, "proto_import_paths", []string{dir})
		}
		c.Collectors = append(c.Collectors, collector)
	}
	return c
}

// retriedWhenWithoutImports is what retried_when says for a file refused
// with no imported file among those stamped for it: the file, the stamped
// file if any, and the other file when the reload waits for it, joined.
func retriedWhenWithoutImports(file, stamped string, hasStamped bool, other string, waits bool) string {
	when := file
	switch {
	case hasStamped && waits:
		when += ", " + stamped + " or " + other
	case hasStamped:
		when += " or " + stamped
	case waits:
		when += " or " + other
	}
	return when + " changes"
}

// retried_when names the file, its stamped file and the other file for a
// file refused with no imported file among those stamped for it
// (retriedWhenWithoutImports), and names the imported files as one more
// thing whose change reads the file again when there are such; without the
// watch it says nothing either way.
func TestRetriedWhenNamesWhatReadsTheFileAgain(t *testing.T) {
	for _, watch := range []bool{true, false} {
		m := &Manager{}
		if watch {
			m.watchInterval = time.Minute
		}
		for _, file := range []struct{ file, stamped, other string }{
			{"the configuration", "a file it names", "the static target file"},
			{"the static target file", "a file its check opens", "the configuration"},
		} {
			for _, hasStamped := range []bool{false, true} {
				for _, waits := range []bool{false, true} {
					var stamped []string
					if hasStamped {
						stamped = []string{file.stamped}
					}
					attrs := m.retriedWhen([]any{"trigger", "watch"}, file.file, stamped, file.other, waits, false)
					if !watch {
						if len(attrs) != 2 {
							t.Fatalf("without the watch the line carries %v", attrs)
						}
						continue
					}
					if want := retriedWhenWithoutImports(file.file, file.stamped, hasStamped, file.other, waits); len(attrs) != 4 || attrs[2] != "retried_when" || attrs[3] != want {
						t.Errorf("stamped %v, waits %v: the line carries %v, want %q", hasStamped, waits, attrs, want)
					}
				}
			}
		}
		if !watch {
			continue
		}
		both := []string{"a file it names", "a file one of those imports"}
		for waits, want := range map[bool]string{
			false: "the configuration, a file it names or a file one of those imports changes",
			true:  "the configuration, a file it names, a file one of those imports or the static target file changes",
		} {
			if attrs := m.retriedWhen(nil, "the configuration", both, "the static target file", waits, false); attrs[1] != want {
				t.Errorf("with imported files, waits %v: retried_when %q, want %q", waits, attrs[1], want)
			}
		}
	}
}
