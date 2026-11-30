//go:build !select_request_types || request_type_http

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/eenchev/prometheus-universal-exporter/internal/transform"
)

// Each list of a key's values is written once (model/values.go,
// transform.NameEscapings), and both the schema and the loader read it: the
// schema's enum of the key is the list, and the loader takes each value of
// it and refuses one besides, naming the list as Choices writes it.
func TestTheSchemaAndTheLoaderReadOneListOfAKeysValues(t *testing.T) {
	// propertyAt is the key at path through the schema's properties and
	// items, nil for none.
	propertyAt := func(schema map[string]any, path []string) map[string]any {
		for _, key := range path {
			if items, ok := schema["items"].(map[string]any); ok {
				schema = items
			}
			properties, _ := schema["properties"].(map[string]any)
			if schema, _ = properties[key].(map[string]any); schema == nil {
				return nil
			}
		}
		return schema
	}
	// enumOf is the enum a rule of the schema gives the key at the end of
	// path where its properties give none, as otlp's rules do once it is
	// enabled.
	var enumOf func(schema any, path []string) any
	enumOf = func(schema any, path []string) any {
		switch node := schema.(type) {
		case map[string]any:
			if len(path) == 0 {
				if enum, ok := node["enum"]; ok {
					return enum
				}
			}
			for key, child := range node {
				rest := path
				if len(path) > 0 && key == path[0] {
					rest = path[1:]
				}
				if enum := enumOf(child, rest); enum != nil {
					return enum
				}
			}
		case []any:
			for _, child := range node {
				if enum := enumOf(child, path); enum != nil {
					return enum
				}
			}
		}
		return nil
	}
	collector := func(keys string) string {
		return "collectors:\n  - name: c\n    request: {type: http}\n    transform: {type: jq}\n" + keys +
			"    metrics:\n      - {name: m, expression: .v}\n"
	}
	for _, c := range []struct {
		path     []string
		values   []string
		document func(value string) string
	}{
		{[]string{"otlp", "compression"}, model.OTLPCompressions, func(v string) string {
			return collector("") + "otlp: {enabled: true, endpoint: 'http://otel:4318', compression: " + v + "}\n"
		}},
		{[]string{"otlp", "metric_names"}, model.OTLPMetricNamings, func(v string) string {
			return collector("") + "otlp: {enabled: true, endpoint: 'http://otel:4318', metric_names: " + v + "}\n"
		}},
		{[]string{"collectors", "name_escaping"}, transform.NameEscapings, func(v string) string { return collector("    name_escaping: " + v + "\n") }},
		{[]string{"collectors", "metric_name_validation_scheme"}, model.NameValidationSchemes, func(v string) string {
			return collector("    metric_name_validation_scheme: " + v + "\n")
		}},
		{[]string{"collectors", "error_handling", "on_decode_error"}, model.ErrorPolicies, func(v string) string {
			return collector("    error_handling: {on_decode_error: " + v + "}\n")
		}},
	} {
		enum := any(nil)
		if key := propertyAt(configSchema(), c.path); key != nil {
			enum = key["enum"]
		}
		if enum == nil {
			enum = enumOf(configSchema()["properties"].(map[string]any)[c.path[0]], c.path[1:])
		}
		if want := optionalEnum(c.values); !reflect.DeepEqual(enum, want) {
			t.Errorf("%v: the schema's enum is %v, want %v", c.path, enum, want)
		}
		load := func(value string) error {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(c.document(value)), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			return err
		}
		for _, value := range c.values {
			if err := load(value); err != nil {
				t.Errorf("%v %s: %v", c.path, value, err)
			}
		}
		if err := load("other"); err == nil || !strings.Contains(err.Error(), model.Choices(c.values)) {
			t.Errorf("%v other: %v, want an error naming %s", c.path, err, model.Choices(c.values))
		}
	}
	for values, want := range map[*[]string]string{&model.MetricTypes: "gauge, counter, histogram, summary or untyped", &model.XOAuth2Grants: "refresh_token or client_credentials"} {
		if got := model.Choices(*values); got != want {
			t.Errorf("Choices %q, want %q", got, want)
		}
	}
}
