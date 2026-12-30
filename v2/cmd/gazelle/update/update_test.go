package update

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/label"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"github.com/bazel-contrib/bazel-gazelle/v2/merger"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	"github.com/bazelbuild/bazel-gazelle/config"
	languagev1 "github.com/bazelbuild/bazel-gazelle/language"
	"github.com/bazelbuild/bazel-gazelle/repo"
	"github.com/bazelbuild/bazel-gazelle/resolve"
)

// TestConfiguredMappedKindResolvesWithoutSourceRule verifies that a configured
// map_kind is registered even when no rule of its source kind was generated
// in the package.
func TestConfiguredMappedKindResolvesWithoutSourceRule(t *testing.T) {
	indexed := false
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BUILD.bazel"), []byte(`
# gazelle:map_kind base_library mapped_library //tools:defs.bzl
`), 0o666); err != nil {
		t.Fatal(err)
	}

	langs := []language.Language{compat.LanguageV2(mapKindTestLanguage{indexed: &indexed})}
	if err := Run(context.Background(), langs, dir, nil); err != nil {
		t.Fatal(err)
	}
	if !indexed {
		t.Fatal("configured mapped rule was not indexed by its source-kind resolver")
	}
}

// mapKindTestLanguage generates only mapped_library. The base_library mapping
// must therefore be taken from configuration rather than from a generated
// base_library rule.
type mapKindTestLanguage struct {
	indexed *bool
}

func (mapKindTestLanguage) Name() string { return "map_kind_test" }

func (mapKindTestLanguage) RegisterFlags(*flag.FlagSet, string, *config.Config) {}

func (mapKindTestLanguage) CheckFlags(*flag.FlagSet, *config.Config) error { return nil }

func (mapKindTestLanguage) KnownDirectives() []string { return nil }

func (mapKindTestLanguage) Configure(*config.Config, string, *rule.File) {}

func (mapKindTestLanguage) Kinds() map[string]rule.KindInfo {
	return map[string]rule.KindInfo{
		"base_library": {ResolveAttrs: map[string]bool{"deps": true}},
	}
}

func (mapKindTestLanguage) Loads() []rule.LoadInfo { return nil }

func (mapKindTestLanguage) Fix(*config.Config, *rule.File) {}

func (l mapKindTestLanguage) Imports(*config.Config, *rule.Rule, *rule.File) []resolve.ImportSpec {
	*l.indexed = true
	return nil
}

func (mapKindTestLanguage) Embeds(*rule.Rule, label.Label) []label.Label { return nil }

func (mapKindTestLanguage) GenerateRules(args languagev1.GenerateArgs) languagev1.GenerateResult {
	if args.Rel != "" {
		return languagev1.GenerateResult{}
	}
	return languagev1.GenerateResult{
		Gen: []*rule.Rule{rule.NewRule("mapped_library", "generated")},
	}
}

func (mapKindTestLanguage) Resolve(_ *config.Config, _ *resolve.RuleIndex, _ *repo.RemoteCache, r *rule.Rule, _ any, _ label.Label) {
}

func TestGeneratedLoadsArePackageSpecific(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"one", "two"} {
		if err := os.Mkdir(filepath.Join(dir, pkg), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, pkg, "BUILD.bazel"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Run(t.Context(), []language.Language{packageLoadTestLanguage{}}, dir, []string{"-r", "-index=all"}); err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"one", "two"} {
		content, err := os.ReadFile(filepath.Join(dir, pkg, "BUILD.bazel"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), `load("//tools:`+pkg+`.bzl", "generated")`) {
			t.Fatalf("%s: unexpected loads:\n%s", pkg, content)
		}
		other := "one"
		if pkg == "one" {
			other = "two"
		}
		if strings.Contains(string(content), "//tools:"+other+".bzl") {
			t.Fatalf("%s: another package's load leaked:\n%s", pkg, content)
		}
	}
}

type packageLoadTestLanguage struct{ imports []any }

func (packageLoadTestLanguage) Name() string           { return "package_load_test" }
func (packageLoadTestLanguage) Kinds() []rule.KindInfo { return []rule.KindInfo{{Name: "generated"}} }
func (l packageLoadTestLanguage) Generate(_ context.Context, args language.GenerateArgs) (language.GenerateResult, error) {
	if args.Rel == "" {
		return language.GenerateResult{}, nil
	}
	return language.GenerateResult{
		Gen:     []*rule.Rule{rule.NewRule("generated", "target")},
		Imports: l.imports,
		Loads:   []rule.LoadInfo{{Name: "//tools:" + args.Rel + ".bzl", Symbols: []string{"generated"}}},
	}, nil
}

type opaqueLoadInfo struct{}

func (opaqueLoadInfo) GazelleLoads() []rule.LoadInfo { panic("opaque imports were inspected") }

func TestGeneratedLoadsIgnoreOpaqueImports(t *testing.T) {
	for _, raw := range []any{(*opaqueLoadInfo)(nil), opaqueLoadInfo{}} {
		dir := t.TempDir()
		for _, pkg := range []string{"", "one"} {
			if err := os.MkdirAll(filepath.Join(dir, pkg), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, pkg, "BUILD.bazel"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Run(t.Context(), []language.Language{packageLoadTestLanguage{imports: []any{raw}}}, dir, []string{"-r"}); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(dir, "one", "BUILD.bazel"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), `load("//tools:one.bzl", "generated")`) {
			t.Fatalf("unexpected loads: %s", content)
		}
	}
}

func TestMappedLoadsOverrideWithoutMutatingCatalog(t *testing.T) {
	names := []string{"unrelated", "generated"}
	loads := []rule.LoadInfo{
		{Name: "//tools:global.bzl", Symbols: names[:1]},
		{Name: "//tools:package.bzl", Symbols: names[1:]},
	}
	mapped := applyKindMappings([]config.MappedKind{{FromKind: "generated", KindName: "wrapped", KindLoad: "//tools:global.bzl"}}, loads)
	if names[1] != "generated" {
		t.Fatalf("catalog mutated: %v", names)
	}
	f := rule.EmptyFile("BUILD.bazel", "")
	rule.NewRule("wrapped", "target").Insert(f)
	merger.NewLoadFixer(mapped).Fix(f)
	if got := string(f.Format()); !strings.Contains(got, `load("//tools:global.bzl", "wrapped")`) {
		t.Fatalf("wrong mapping: %s", got)
	}
	mapped = applyKindMappings([]config.MappedKind{{FromKind: "generated", KindName: "generated", KindLoad: "//tools:global.bzl"}}, loads)
	f = rule.EmptyFile("BUILD.bazel", "")
	rule.NewRule("generated", "target").Insert(f)
	merger.NewLoadFixer(mapped).Fix(f)
	if got := string(f.Format()); !strings.Contains(got, `load("//tools:global.bzl", "generated")`) {
		t.Fatalf("wrong mapping: %s", got)
	}
}

func TestUnusedMappedKindDoesNotOverrideUsedLoad(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"WORKSPACE":       "",
		"BUILD.bazel":     "# gazelle:map_kind source_proto wrapped //tools:proto.bzl\n",
		"app/BUILD.bazel": "# gazelle:map_kind source_library wrapped //tools:wrapper.bzl\n",
	}
	for path, content := range files {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := Run(t.Context(), []language.Language{unusedMappingTestLanguage{}}, dir, []string{"-r", "-index=all", "-strict"}); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(dir, "app", "BUILD.bazel"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), `load("//tools:wrapper.bzl", "wrapped")`) || strings.Contains(string(content), "//tools:proto.bzl") {
			t.Fatalf("unused mapping overrode generated rule: %s", content)
		}
	}
}

type unusedMappingTestLanguage struct{}

func (unusedMappingTestLanguage) Name() string { return "unused_mapping_test" }
func (unusedMappingTestLanguage) Kinds() []rule.KindInfo {
	return []rule.KindInfo{{Name: "source_library"}, {Name: "source_proto"}}
}
func (unusedMappingTestLanguage) Generate(_ context.Context, args language.GenerateArgs) (language.GenerateResult, error) {
	if args.Rel != "app" {
		return language.GenerateResult{}, nil
	}
	return language.GenerateResult{
		Gen:   []*rule.Rule{rule.NewRule("source_library", "target")},
		Empty: []*rule.Rule{rule.NewRule("source_proto", "unused")},
	}, nil
}

type retainedMappingTestLanguage struct{}

func (retainedMappingTestLanguage) Name() string { return "retained_mapping_test" }
func (retainedMappingTestLanguage) Kinds() []rule.KindInfo {
	return []rule.KindInfo{
		{Name: "source", NonEmptyAttrs: map[string]bool{"srcs": true}},
		{Name: "wrapped", LoadedFrom: label.New("", "tools", "global.bzl")},
	}
}
func (retainedMappingTestLanguage) Generate(context.Context, language.GenerateArgs) (language.GenerateResult, error) {
	return language.GenerateResult{Empty: []*rule.Rule{rule.NewRule("source", "retained")}}, nil
}

func TestRetainedEmptyRuleKeepsMappedLoad(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	const content = `# gazelle:map_kind source wrapped //tools:wrapper.bzl
load("//tools:wrapper.bzl", "wrapped")
wrapped(name = "retained")  # keep
`
	file := filepath.Join(dir, "BUILD.bazel")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), []language.Language{retainedMappingTestLanguage{}}, dir, []string{"-strict"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `load("//tools:wrapper.bzl", "wrapped")`) || strings.Contains(string(got), "//tools:global.bzl") {
		t.Fatalf("retained mapping lost its load: %s", got)
	}
}

type collidingRetainedMappingTestLanguage struct{}

func (collidingRetainedMappingTestLanguage) Name() string { return "colliding_retained_mapping_test" }
func (collidingRetainedMappingTestLanguage) Kinds() []rule.KindInfo {
	return []rule.KindInfo{
		{Name: "source_library", NonEmptyAttrs: map[string]bool{"srcs": true}},
		{Name: "source_test", NonEmptyAttrs: map[string]bool{"srcs": true}},
		{Name: "library_helper", LoadedFrom: label.New("", "", "lib.bzl")},
		{Name: "component", LoadedFrom: label.New("", "", "test.bzl")},
	}
}
func (collidingRetainedMappingTestLanguage) Generate(context.Context, language.GenerateArgs) (language.GenerateResult, error) {
	return language.GenerateResult{Empty: []*rule.Rule{rule.NewRule("source_library", "smoke")}}, nil
}

func TestEmptyMappingDoesNotChangeKeptRuleLoad(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	const content = `load("//:test.bzl", "component")
# gazelle:map_kind source_library component //:lib.bzl
# gazelle:map_kind source_test component //:test.bzl
component(name = "smoke", srcs = ["//:shared_test.go"])  # keep
`
	file := filepath.Join(dir, "BUILD.bazel")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Run(t.Context(), []language.Language{collidingRetainedMappingTestLanguage{}}, dir, []string{"-strict"}); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), `load("//:test.bzl", "component")`) || strings.Contains(string(got), `load("//:lib.bzl"`) {
			t.Fatalf("cleanup mapping changed the kept test's load: %s", got)
		}
	}
}

type changingLoadsTestLanguage struct {
	paths    []string
	generate bool
}

func (changingLoadsTestLanguage) Name() string { return "changing_loads_test" }
func (changingLoadsTestLanguage) Kinds() []rule.KindInfo {
	return []rule.KindInfo{{Name: "generated", NonEmptyAttrs: map[string]bool{"srcs": true}}}
}
func (l changingLoadsTestLanguage) Generate(_ context.Context, args language.GenerateArgs) (language.GenerateResult, error) {
	if args.Rel != "one" {
		return language.GenerateResult{}, nil
	}
	var result language.GenerateResult
	for _, path := range l.paths {
		result.Loads = append(result.Loads, rule.LoadInfo{Name: path, Symbols: []string{"generated"}})
	}
	r := rule.NewRule("generated", "target")
	if l.generate {
		result.Gen = []*rule.Rule{r}
	} else {
		result.Empty = []*rule.Rule{r}
	}
	return result, nil
}

func TestGeneratedLoadCatalogTracksMovesAndRemoval(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "one"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "one", "BUILD.bazel")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for i, lang := range []changingLoadsTestLanguage{
		{paths: []string{"//tools:old.bzl"}, generate: true},
		{paths: []string{"//tools:old.bzl", "//tools:new.bzl"}, generate: true},
		{paths: []string{"//tools:old.bzl", "//tools:new.bzl"}},
	} {
		if err := Run(t.Context(), []language.Language{lang}, dir, []string{"-r", "-strict"}); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0:
			if !strings.Contains(string(content), `load("//tools:old.bzl", "generated")`) {
				t.Fatalf("initial load missing: %s", content)
			}
		case 1:
			if !strings.Contains(string(content), `load("//tools:new.bzl", "generated")`) || strings.Contains(string(content), "//tools:old.bzl") {
				t.Fatalf("load was not moved: %s", content)
			}
		case 2:
			if len(content) != 0 {
				t.Fatalf("obsolete generated content remains: %s", content)
			}
		}
	}
}
