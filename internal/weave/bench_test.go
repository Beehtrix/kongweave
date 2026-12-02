package weave

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// BenchmarkLoadLarge covers 3,000 services with one route and one plugin each,
// plus resource-level and field-level patches, to catch quadratic build time.
func BenchmarkLoadLarge(b *testing.B) {
	const n = 3000
	dir := b.TempDir()
	put := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			b.Fatal(err)
		}
	}
	var base, patch strings.Builder
	base.WriteString("_format_version: \"3.0\"\nservices:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&base, "  - name: s%d\n    host: h%d.example.com\n    routes:\n      - name: r%d\n        paths: [/p%d]\n        plugins:\n          - name: rate-limiting\n            config: {minute: 1}\n", i, i, i, i)
	}
	patch.WriteString("patches:\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&patch, "  - op: merge\n    target: {kind: services, name: s%d}\n    value: {retries: 3}\n", i)
	}
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&patch, "  - op: replace\n    target: {kind: plugins, name: rate-limiting, scope: {route: r%d}}\n    field: /config/minute\n    value: 5\n", i)
	}
	put(filepath.Join(dir, "base", "kong.yaml"), base.String())
	put(filepath.Join(dir, "ov", "p.yaml"), patch.String())
	put(filepath.Join(dir, "ov", "overlay.yaml"), "apiVersion: kongweave/v1alpha1\nformat: deck\nbase: {file: ../base/kong.yaml}\npatches: [p.yaml]\n")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Load(filepath.Join(dir, "ov")); err != nil {
			b.Fatal(err)
		}
	}
}
