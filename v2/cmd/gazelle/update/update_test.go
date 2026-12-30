package update

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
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

func TestSkipUnchangedFormattingIsOptIn(t *testing.T) {
	original := []byte("filegroup( name=\"target\" )\n")
	for _, skip := range []bool{false, true} {
		t.Run(fmt.Sprint(skip), func(t *testing.T) {
			t.Setenv("GAZELLE_SKIP_FORMAT_UNCHANGED", "")
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "BUILD.bazel")
			if err := os.WriteFile(file, original, 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"-mode=fix"}
			if skip {
				args = append(args, "-skip_format_unchanged")
			}
			if err := Run(t.Context(), nil, dir, args); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(got, original) != skip {
				t.Fatalf("skip=%v: got %q", skip, got)
			}
		})
	}
}

func TestParallelFormattingMatchesSerial(t *testing.T) {
	var want [][]byte
	for _, jobs := range []string{"1", "4"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		for i := range 32 {
			pkg := filepath.Join(dir, fmt.Sprint(i))
			if err := os.Mkdir(pkg, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pkg, "BUILD.bazel"), []byte("filegroup( name = \"target\",srcs=[\"b\",\"a\"] )\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := Run(t.Context(), nil, dir, []string{"-r", "-mode=fix", "-jobs=" + jobs}); err != nil {
			t.Fatal(err)
		}
		var got [][]byte
		for i := range 32 {
			content, err := os.ReadFile(filepath.Join(dir, fmt.Sprint(i), "BUILD.bazel"))
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, content)
		}
		if want == nil {
			want = got
		} else {
			for i := range got {
				if !bytes.Equal(want[i], got[i]) {
					t.Fatalf("package %d differs between serial and parallel formatting", i)
				}
			}
		}
	}
}

func TestParallelFormattingWritesEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "BUILD.bazel")
	if err := os.WriteFile(file, []byte(`filegroup(name="target",srcs=["old"])`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), []language.Language{removeRuleTestLanguage{}}, dir, []string{"-jobs=2"}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(content) != 0 {
		t.Fatalf("expected empty file, got %q", content)
	}
}

type removeRuleTestLanguage struct{}

func (removeRuleTestLanguage) Name() string { return "remove_rule_test" }
func (removeRuleTestLanguage) Kinds() []rule.KindInfo {
	return []rule.KindInfo{{Name: "filegroup", MergeableAttrs: map[string]bool{"srcs": true}, NonEmptyAttrs: map[string]bool{"srcs": true}}}
}
func (removeRuleTestLanguage) Generate(context.Context, language.GenerateArgs) (language.GenerateResult, error) {
	return language.GenerateResult{Empty: []*rule.Rule{rule.NewRule("filegroup", "target")}}, nil
}

func TestMappedKindsCacheKeyPreservesOrder(t *testing.T) {
	a := config.MappedKind{FromKind: "filegroup", KindName: "wrapped", KindLoad: "//tools:a.bzl"}
	b := config.MappedKind{FromKind: "alias", KindName: "other", KindLoad: "//tools:b.bzl"}
	if mappedKindsCacheKey([]config.MappedKind{a, b}) == mappedKindsCacheKey([]config.MappedKind{b, a}) {
		t.Fatal("mapping order lost")
	}
}

type sharedExprLanguage struct{ expr any }

func (sharedExprLanguage) Name() string           { return "shared_expr" }
func (sharedExprLanguage) Kinds() []rule.KindInfo { return []rule.KindInfo{{Name: "filegroup"}} }
func (l sharedExprLanguage) Generate(_ context.Context, args language.GenerateArgs) (language.GenerateResult, error) {
	r := rule.NewRule("filegroup", "generated")
	r.SetAttr("srcs", l.expr)
	return language.GenerateResult{Gen: []*rule.Rule{r}}, nil
}
func TestSharedExpressionsFormatSeriallyByDefault(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		pkg := filepath.Join(dir, fmt.Sprint(i))
		if err := os.Mkdir(pkg, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg, "BUILD.bazel"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expr := rule.ExprFromValue([]string{"a.txt", "z.txt"})
	if err := Run(t.Context(), []language.Language{sharedExprLanguage{expr: expr}}, dir, []string{"-r"}); err != nil {
		t.Fatal(err)
	}
}
