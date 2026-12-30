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

type packageLoadTestLanguage struct{}

func (packageLoadTestLanguage) Name() string           { return "package_load_test" }
func (packageLoadTestLanguage) Kinds() []rule.KindInfo { return []rule.KindInfo{{Name: "generated"}} }
func (packageLoadTestLanguage) Generate(_ context.Context, args language.GenerateArgs) (language.GenerateResult, error) {
	if args.Rel == "" {
		return language.GenerateResult{}, nil
	}
	return language.GenerateResult{
		Gen:   []*rule.Rule{rule.NewRule("generated", "target")},
		Loads: []rule.LoadInfo{{Name: "//tools:" + args.Rel + ".bzl", Symbols: []string{"generated"}}},
	}, nil
}
