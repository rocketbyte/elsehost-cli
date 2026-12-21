// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestSchemaMatchesTypes checks that the schema describes exactly the fields
// that the manifest types read, so that the two can't drift apart.
func TestSchemaMatchesTypes(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(Schema, &schema); err != nil {
		t.Fatalf("invalid schema: %v", err)
	}
	object := func(path ...string) map[string]any {
		current := any(schema)
		for _, key := range path {
			current = current.(map[string]any)[key]
		}
		return current.(map[string]any)
	}
	defs := object("$defs")
	service := defs["service"].(map[string]any)["properties"].(map[string]any)
	build := service["build"].(map[string]any)["oneOf"].([]any)[1].(map[string]any)["properties"].(map[string]any)
	healthcheck := defs["healthcheck"].(map[string]any)["oneOf"].([]any)[1].(map[string]any)["properties"].(map[string]any)
	process := defs["process"].(map[string]any)["oneOf"].([]any)[1].(map[string]any)["properties"].(map[string]any)
	resources := service["resources"].(map[string]any)["properties"].(map[string]any)
	environment := object("properties", "environments")["oneOf"].([]any)[1].(map[string]any)["additionalProperties"].(map[string]any)["properties"].(map[string]any)

	for _, test := range []struct {
		name   string
		fields map[string]any
		value  any
	}{
		{"manifest", object("properties"), Manifest{}},
		{"hooks", object("properties", "hooks", "properties"), Hooks{}},
		{"sync", object("properties", "sync", "properties"), Sync{}},
		{"service", service, Service{}},
		{"build", build, Build{}},
		{"healthcheck", healthcheck, Healthcheck{}},
		{"process", process, Process{}},
		{"resources", resources, Resources{}},
		{"environment", environment, environmentSettings{}},
	} {
		if got, want := keys(test.fields), yamlFields(test.value); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: schema has %v, types have %v", test.name, got, want)
		}
	}
}

// yamlFields returns the YAML field names of a struct.
func yamlFields(value any) []string {
	var names []string
	kind := reflect.TypeOf(value)
	for i := 0; i < kind.NumField(); i++ {
		name, _, _ := strings.Cut(kind.Field(i).Tag.Get("yaml"), ",")
		if name != "" && name != "-" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func keys(fields map[string]any) []string {
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
