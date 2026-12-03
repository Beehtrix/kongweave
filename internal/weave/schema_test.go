package weave

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type schemaNode = map[string]any

func loadSchema(t *testing.T, name string) schemaNode {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "public", "schema", "v1alpha1", name))
	if err != nil {
		t.Fatal(err)
	}
	var s schemaNode
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("%s is not valid JSON: %v", name, err)
	}
	return s
}

func child(t *testing.T, n schemaNode, path ...string) schemaNode {
	t.Helper()
	for _, p := range path {
		next, ok := n[p].(map[string]any)
		if !ok {
			t.Fatalf("missing schema object %q", p)
		}
		n = next
	}
	return n
}

func schemaKeys(n schemaNode) []string {
	var ks []string
	for k := range n {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

func sortedStrings(t *testing.T, v any) []string {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("expected a JSON array, got %T", v)
	}
	var out []string
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			t.Fatalf("expected a string, got %T", e)
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func sortedCopy(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}

func TestSchemasMatchEngineKeys(t *testing.T) {
	overlay := loadSchema(t, "overlay.schema.json")
	patches := loadSchema(t, "patches.schema.json")
	cases := []struct {
		name   string
		object schemaNode
		engine []string
	}{
		{"overlay", overlay, overlayKeys},
		{"overlay base", child(t, overlay, "properties", "base"), baseKeys},
		{"patch file", patches, patchFileKeys},
		{"operation", child(t, patches, "$defs", "operation"), operationKeys},
		{"target", child(t, patches, "$defs", "target"), targetKeys},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := schemaKeys(child(t, c.object, "properties"))
			if !slices.Equal(got, sortedCopy(c.engine)) {
				t.Fatalf("schema keys %v, engine keys %v", got, sortedCopy(c.engine))
			}
			if c.object["additionalProperties"] != false {
				t.Fatal("additionalProperties must be false")
			}
		})
	}
}

func TestSchemasMatchEngineValues(t *testing.T) {
	overlay := loadSchema(t, "overlay.schema.json")
	patches := loadSchema(t, "patches.schema.json")
	op := child(t, patches, "$defs", "operation")

	if got := child(t, overlay, "properties", "apiVersion")["const"]; got != apiVersion {
		t.Fatalf("schema apiVersion %v, engine %q", got, apiVersion)
	}
	if got := sortedStrings(t, child(t, op, "properties", "op")["enum"]); !slices.Equal(got, sortedCopy(supportedOps)) {
		t.Fatalf("schema ops %v, engine ops %v", got, sortedCopy(supportedOps))
	}
	for _, f := range sortedStrings(t, child(t, overlay, "properties", "format")["enum"]) {
		if _, err := newAdapter(f); err != nil {
			t.Fatalf("schema format %q is rejected by the engine: %v", f, err)
		}
	}
	if _, err := newAdapter("other"); err == nil {
		t.Fatal("engine accepts a format outside the schema enum")
	}
	if got := child(t, op, "if", "properties", "op")["const"]; got != "remove" {
		t.Fatalf("value condition must key on remove, got %v", got)
	}
}
