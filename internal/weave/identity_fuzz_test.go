package weave

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const fuzzDeckBase = `_format_version: "3.0"
services:
  - name: api
    host: api.example.com
    routes:
      - name: echo
        paths: [/echo]
        plugins:
          - name: rate-limiting
            config: {minute: 10}
    plugins:
      - name: cors
consumers:
  - username: alice
plugins:
  - name: rate-limiting
    consumer: alice
    instance_name: alice-limit
`

// Small pools so that generated operations collide with existing resources.
var (
	fuzzServices  = []string{"api", "web"}
	fuzzRoutes    = []string{"echo", "home"}
	fuzzConsumers = []string{"alice", "bob"}
	fuzzPlugins   = []string{"rate-limiting", "cors"}
	fuzzInstances = []string{"alice-limit", "shared"}
)

type fuzzBytes struct{ data []byte }

func (b *fuzzBytes) pick(n int) int {
	if len(b.data) == 0 {
		return 0
	}
	v := int(b.data[0]) % n
	b.data = b.data[1:]
	return v
}

func (b *fuzzBytes) oneOf(pool []string) string { return pool[b.pick(len(pool))] }

// pluginScope returns nil for "scope omitted", which only selectors accept.
func (b *fuzzBytes) pluginScope(allowNil bool) map[string]string {
	choice := b.pick(7)
	if choice == 0 && !allowNil {
		choice = 1
	}
	switch choice {
	case 0:
		return nil
	case 1:
		return map[string]string{}
	case 2:
		return map[string]string{"service": b.oneOf(fuzzServices)}
	case 3:
		return map[string]string{"route": b.oneOf(fuzzRoutes)}
	case 4:
		return map[string]string{"consumer": b.oneOf(fuzzConsumers)}
	case 5:
		return map[string]string{"service": b.oneOf(fuzzServices), "consumer": b.oneOf(fuzzConsumers)}
	default:
		return map[string]string{"route": b.oneOf(fuzzRoutes), "consumer": b.oneOf(fuzzConsumers)}
	}
}

// reference exercises both literal and {name: x} relation spellings.
func (b *fuzzBytes) reference(key, id string) any {
	if b.pick(2) == 0 {
		return id
	}
	field := "name"
	if key == "consumer" {
		field = "username"
	}
	return map[string]any{field: id}
}

func (b *fuzzBytes) pluginValue(name string, scope map[string]string) map[string]any {
	v := map[string]any{"name": name, "config": map[string]any{"minute": b.pick(100)}}
	for k, id := range scope {
		v[k] = b.reference(k, id)
	}
	if b.pick(3) == 0 {
		v["instance_name"] = b.oneOf(fuzzInstances)
	}
	return v
}

func (b *fuzzBytes) nestedPlugins() []any {
	var out []any
	for i := b.pick(3); i > 0; i-- {
		out = append(out, b.pluginValue(b.oneOf(fuzzPlugins), nil))
	}
	return out
}

func (b *fuzzBytes) resourceValue(kind, id string, scope map[string]string) map[string]any {
	var v map[string]any
	switch kind {
	case "services":
		v = map[string]any{"name": id, "host": id + ".example.com"}
		var routes []any
		for i := b.pick(3); i > 0; i-- {
			routes = append(routes, map[string]any{"name": b.oneOf(fuzzRoutes), "paths": []string{"/" + id}})
		}
		if routes != nil {
			v["routes"] = routes
		}
	case "routes":
		v = map[string]any{"name": id, "paths": []string{"/" + id}}
		if s, ok := scope["service"]; ok {
			v["service"] = b.reference("service", s)
		}
	case "consumers":
		v = map[string]any{"username": id}
	default:
		if b.pick(4) == 0 {
			scope = b.pluginScope(false)
		}
		return b.pluginValue(id, scope)
	}
	if plugins := b.nestedPlugins(); plugins != nil {
		v["plugins"] = plugins
	}
	return v
}

func (b *fuzzBytes) deckOperation() map[string]any {
	kind := []string{"services", "routes", "consumers", "plugins"}[b.pick(4)]
	var id string
	var scope map[string]string
	switch kind {
	case "services":
		id = b.oneOf(fuzzServices)
	case "routes":
		id = b.oneOf(fuzzRoutes)
		if b.pick(2) == 0 {
			scope = map[string]string{"service": b.oneOf(fuzzServices)}
		}
	case "consumers":
		id = b.oneOf(fuzzConsumers)
	default:
		id = b.oneOf(fuzzPlugins)
		scope = b.pluginScope(true)
	}
	target := map[string]any{"kind": kind, "name": id}
	if scope != nil {
		target["scope"] = scope
	}
	if kind == "plugins" && b.pick(4) == 0 {
		target["instance_name"] = b.oneOf(fuzzInstances)
	}
	o := map[string]any{"target": target}
	switch b.pick(6) {
	case 0:
		o["op"] = "add"
		o["value"] = b.resourceValue(kind, id, scope)
	case 1:
		o["op"] = "remove"
	case 2:
		o["op"] = "replace"
		o["value"] = b.resourceValue(kind, id, scope)
	case 3:
		o["op"] = "merge"
		o["value"] = map[string]any{"tags": []string{"fuzz"}}
	case 4:
		// Identity-bearing fields must be rejected; if one slips through, the
		// oracle sees the resulting collision.
		field := []string{"/name", "/instance_name", "/service", "/consumer"}[b.pick(4)]
		o["op"] = []string{"add", "replace", "remove"}[b.pick(3)]
		o["field"] = field
		if o["op"] != "remove" {
			o["value"] = b.oneOf(append(append([]string{}, fuzzServices...), fuzzInstances...))
		}
	default:
		o["op"] = []string{"add", "replace"}[b.pick(2)]
		o["field"] = "/plugins"
		o["value"] = b.nestedPlugins()
	}
	return o
}

// FuzzDeckIdentityUniqueness applies random patch sequences and checks the
// published config.yaml against Kong's uniqueness rules. The oracle is written
// independently of adapter.index so that a bug shared by the engine's own
// validation and its identity keys cannot hide itself.
func FuzzDeckIdentityUniqueness(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0})
	f.Add([]byte{3, 0, 2, 1, 0, 2, 3, 1, 1, 0, 0})
	f.Add([]byte{3, 1, 4, 0, 2, 1, 1, 0, 1, 0, 0})
	f.Add([]byte{0, 1, 0, 2, 2, 1, 0, 1, 0, 3, 2})
	f.Add([]byte{1, 0, 0, 0, 5, 1, 2, 3, 3, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		runIdentityFuzz(t, "deck", fuzzDeckBase, data, (*fuzzBytes).deckOperation, deckIdentityViolations)
	})
}

func runIdentityFuzz(t *testing.T, format, base string, data []byte, operation func(*fuzzBytes) map[string]any, violations func(*testing.T, []byte) []string) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "base.yaml"), base)
	write(t, filepath.Join(dir, "overlay.yaml"), "apiVersion: kongweave/v1alpha1\nformat: "+format+"\nbase: {file: base.yaml}\npatches: [patch.yaml]\n")
	b := &fuzzBytes{data: data}
	// Greedily keep only accepted operations so each input reaches a deep
	// state instead of stopping at the first rejected patch.
	var accepted []any
	for i := 0; i < 8 && len(b.data) > 0; i++ {
		candidate := append(append([]any{}, accepted...), operation(b))
		patch, err := yaml.Marshal(map[string]any{"patches": candidate})
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "patch.yaml"), string(patch))
		r, err := Load(dir)
		if err != nil {
			continue
		}
		accepted = candidate
		out := filepath.Join(dir, fmt.Sprintf("out%d", i))
		if err := r.Write(out); err != nil {
			t.Fatalf("write failed after accepted patches: %v\n%s", err, patch)
		}
		config, err := os.ReadFile(filepath.Join(out, "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if problems := violations(t, config); len(problems) > 0 {
			t.Fatalf("identity violated: %s\npatch:\n%s\nconfig:\n%s", strings.Join(problems, "; "), patch, config)
		}
	}
}

// deckIdentityViolations restates Kong's constraints from scratch: service and
// route names, consumer usernames, and plugin instance_name are global; a plugin
// is unique by name plus its service/route/consumer binding, wherever declared.
func deckIdentityViolations(t *testing.T, config []byte) []string {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(config, &doc); err != nil {
		t.Fatalf("published config is not YAML: %v", err)
	}
	seen := map[string]int{}
	ref := func(v any, field string) string {
		switch x := v.(type) {
		case string:
			return x
		case map[string]any:
			s, _ := x[field].(string)
			return s
		}
		return ""
	}
	list := func(m map[string]any, key string) []map[string]any {
		var out []map[string]any
		items, _ := m[key].([]any)
		for _, item := range items {
			if r, ok := item.(map[string]any); ok {
				out = append(out, r)
			}
		}
		return out
	}
	var plugins func(owner map[string]any, inherited map[string]string)
	plugins = func(owner map[string]any, inherited map[string]string) {
		for _, p := range list(owner, "plugins") {
			binding := map[string]string{}
			for _, k := range []string{"service", "route"} {
				binding[k] = ref(p[k], "name")
			}
			binding["consumer"] = ref(p["consumer"], "username")
			for k, v := range inherited {
				binding[k] = v
			}
			name, _ := p["name"].(string)
			seen[fmt.Sprintf("plugin %s service=%q route=%q consumer=%q", name, binding["service"], binding["route"], binding["consumer"])]++
			if inst, ok := p["instance_name"].(string); ok {
				seen["plugin instance_name "+inst]++
			}
		}
	}
	routes := func(owner map[string]any) {
		for _, r := range list(owner, "routes") {
			name, _ := r["name"].(string)
			seen["route "+name]++
			plugins(r, map[string]string{"route": name})
		}
	}
	for _, s := range list(doc, "services") {
		name, _ := s["name"].(string)
		seen["service "+name]++
		routes(s)
		plugins(s, map[string]string{"service": name})
	}
	routes(doc)
	for _, c := range list(doc, "consumers") {
		name, _ := c["username"].(string)
		seen["consumer "+name]++
		plugins(c, map[string]string{"consumer": name})
	}
	plugins(doc, nil)
	var problems []string
	for k, n := range seen {
		if n > 1 {
			problems = append(problems, fmt.Sprintf("%s appears %d times", k, n))
		}
	}
	sort.Strings(problems)
	return problems
}

func TestDeckIdentityOracleDetectsCollisions(t *testing.T) {
	config := `services:
  - name: api
    plugins: [{name: cors}]
    routes: [{name: echo}]
routes: [{name: echo}]
plugins: [{name: cors, service: {name: api}}]
`
	got := strings.Join(deckIdentityViolations(t, []byte(config)), "; ")
	for _, want := range []string{"route echo appears 2 times", `plugin cors service="api"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("oracle missed %q: %s", want, got)
		}
	}
	if problems := deckIdentityViolations(t, []byte(fuzzDeckBase)); len(problems) > 0 {
		t.Fatalf("oracle rejects the valid base: %v", problems)
	}
}

const fuzzKongctlBase = `portals:
  - ref: portal
    name: portal
    pages:
      - ref: welcome
        slug: welcome
apis:
  - ref: catalog
    name: catalog
    versions:
      - ref: v1
        version: v1
ai_gateways:
  - ref: gateway
    name: gateway
    models:
      - ref: chat
        name: chat
ai_gateway_models:
  - ref: embed
    ai_gateway: !ref gateway
    name: embed
`

// fuzzRefs is shared by every kind because kongctl refs are global: a child may
// collide with a parent or with a resource of an unrelated kind.
var fuzzRefs = []string{"portal", "catalog", "gateway", "welcome", "v1", "chat", "embed", "shared"}

type fuzzKongctlKind struct {
	kind, parent, scope, nested string
	// own biases selection toward refs of this kind so that remove, replace,
	// and merge usually hit an existing resource.
	own []string
}

var fuzzKongctlKinds = []fuzzKongctlKind{
	{kind: "portals", own: []string{"portal", "portal2"}},
	{kind: "apis", own: []string{"catalog", "catalog2"}},
	{kind: "ai_gateways", own: []string{"gateway", "gateway2"}},
	{kind: "portal_pages", parent: "portals", scope: "portal", nested: "pages", own: []string{"welcome", "page2"}},
	{kind: "api_versions", parent: "apis", scope: "api", nested: "versions", own: []string{"v1", "v2"}},
	{kind: "ai_gateway_models", parent: "ai_gateways", scope: "ai_gateway", nested: "models", own: []string{"chat", "embed"}},
}

func (b *fuzzBytes) kongctlRef(k fuzzKongctlKind) string {
	if b.pick(3) == 0 {
		return b.oneOf(fuzzRefs)
	}
	return b.oneOf(k.own)
}

func fuzzKongctlKindOf(kind string) fuzzKongctlKind {
	for _, k := range fuzzKongctlKinds {
		if k.kind == kind {
			return k
		}
	}
	panic(kind)
}

func (b *fuzzBytes) kongctlChildren() []any {
	var out []any
	for i := b.pick(3); i > 0; i-- {
		out = append(out, map[string]any{"ref": b.oneOf(fuzzRefs), "name": "child"})
	}
	return out
}

func (b *fuzzBytes) kongctlValue(k fuzzKongctlKind, ref string, scope map[string]string) map[string]any {
	v := map[string]any{"ref": ref, "name": ref}
	if k.parent == "" {
		for _, c := range fuzzKongctlKinds {
			if c.parent == k.kind && b.pick(2) == 0 {
				if children := b.kongctlChildren(); children != nil {
					v[c.nested] = children
				}
			}
		}
		return v
	}
	parent, ok := scope[k.scope]
	if !ok {
		parent = b.kongctlRef(fuzzKongctlKindOf(k.parent))
	}
	// Both spellings of a flat child's parent reference must resolve alike.
	if b.pick(2) == 0 {
		v[k.scope] = parent
	} else {
		v[k.scope] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!ref", Value: parent}
	}
	return v
}

func (b *fuzzBytes) kongctlOperation() map[string]any {
	k := fuzzKongctlKinds[b.pick(len(fuzzKongctlKinds))]
	ref := b.kongctlRef(k)
	target := map[string]any{"kind": k.kind, "ref": ref}
	var scope map[string]string
	if k.parent != "" && b.pick(2) == 0 {
		scope = map[string]string{k.scope: b.kongctlRef(fuzzKongctlKindOf(k.parent))}
		target["scope"] = scope
	}
	o := map[string]any{"target": target}
	switch b.pick(6) {
	case 0:
		o["op"] = "add"
		o["value"] = b.kongctlValue(k, ref, scope)
	case 1:
		o["op"] = "remove"
	case 2:
		o["op"] = "replace"
		o["value"] = b.kongctlValue(k, ref, scope)
	case 3:
		o["op"] = "merge"
		o["value"] = map[string]any{"description": "fuzz"}
	case 4:
		field := "/ref"
		if k.scope != "" && b.pick(2) == 0 {
			field = "/" + k.scope
		}
		o["op"] = []string{"add", "replace", "remove"}[b.pick(3)]
		o["field"] = field
		if o["op"] != "remove" {
			o["value"] = b.oneOf(fuzzRefs)
		}
	default:
		// Nested collections are protected; a field write that slips through
		// would bypass the add path's identity checks.
		for _, c := range fuzzKongctlKinds {
			if c.parent == k.kind {
				o["field"] = "/" + c.nested
			}
		}
		if o["field"] == nil {
			o["field"] = "/" + k.scope
		}
		o["op"] = []string{"add", "replace"}[b.pick(2)]
		o["value"] = b.kongctlChildren()
	}
	return o
}

func FuzzKongctlIdentityUniqueness(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 7, 0, 0})
	f.Add([]byte{3, 7, 0, 0, 0})
	f.Add([]byte{1, 0, 2, 0, 1, 1, 3})
	f.Add([]byte{4, 4, 1, 1, 2, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		runIdentityFuzz(t, "kongctl", fuzzKongctlBase, data, (*fuzzBytes).kongctlOperation, kongctlIdentityViolations)
	})
}

// kongctlIdentityViolations restates kongctl's rule from scratch: every ref is
// unique across the whole document, whether declared flat or nested. It walks
// yaml.Node because decoding into any rejects the !ref and !file tags.
func kongctlIdentityViolations(t *testing.T, config []byte) []string {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal(config, &doc); err != nil {
		t.Fatalf("published config is not YAML: %v", err)
	}
	nested := map[string][]string{
		"portals":        {"pages"},
		"apis":           {"versions", "documents", "publications"},
		"ai_gateways":    {"models", "model_providers", "policies", "data_plane_certificates"},
		"control_planes": {"data_plane_certificates"},
	}
	seen := map[string]int{}
	var collect func(list *yaml.Node, children []string)
	collect = func(list *yaml.Node, children []string) {
		if list == nil {
			return
		}
		for _, r := range list.Content {
			if ref := get(r, "ref"); ref != nil {
				seen[ref.Value]++
			}
			for _, c := range children {
				collect(get(r, c), nil)
			}
		}
	}
	root := doc.Content[0]
	for i := 0; i < len(root.Content); i += 2 {
		if key := root.Content[i].Value; !strings.HasPrefix(key, "_") {
			collect(root.Content[i+1], nested[key])
		}
	}
	var problems []string
	for ref, n := range seen {
		if n > 1 {
			problems = append(problems, fmt.Sprintf("ref %s appears %d times", ref, n))
		}
	}
	sort.Strings(problems)
	return problems
}

func TestKongctlIdentityOracleDetectsCollisions(t *testing.T) {
	config := `apis:
  - ref: shared
    versions: [{ref: v1}]
portals: [{ref: shared}]
api_versions: [{ref: v1, api: !ref shared}]
`
	got := strings.Join(kongctlIdentityViolations(t, []byte(config)), "; ")
	if got != "ref shared appears 2 times; ref v1 appears 2 times" {
		t.Fatalf("oracle result: %s", got)
	}
	if problems := kongctlIdentityViolations(t, []byte(fuzzKongctlBase)); len(problems) > 0 {
		t.Fatalf("oracle rejects the valid base: %v", problems)
	}
}
