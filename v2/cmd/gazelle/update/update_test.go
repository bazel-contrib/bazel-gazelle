package update

import (
	"context"
	"errors"
	"flag"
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

// TestRunHonorsCanceledContext verifies that canceling the caller's context
// while the repository is being walked stops Run with the context error and
// leaves the repository untouched.
func TestRunHonorsCanceledContext(t *testing.T) {
	indexed := false
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o777); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	langs := []language.Language{compat.LanguageV2(cancelingTestLanguage{
		mapKindTestLanguage: mapKindTestLanguage{indexed: &indexed},
		cancel:              cancel,
	})}
	err := Run(ctx, langs, dir, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run returned %v; want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "BUILD.bazel")); !os.IsNotExist(err) {
		t.Errorf("BUILD.bazel was written after cancellation (stat error: %v)", err)
	}
	if indexed {
		t.Error("rules were indexed after cancellation")
	}
}

// TestRunStopsBeforeWritingWhenCanceledDuringResolve verifies that a
// cancellation during dependency resolution, which the walk does not see,
// still stops Run before any BUILD file is written.
func TestRunStopsBeforeWritingWhenCanceledDuringResolve(t *testing.T) {
	indexed := false
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "WORKSPACE"), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resolved := false
	langs := []language.Language{compat.LanguageV2(resolveCancelingTestLanguage{
		mapKindTestLanguage: mapKindTestLanguage{indexed: &indexed},
		cancel:              cancel,
		resolved:            &resolved,
	})}
	err := Run(ctx, langs, dir, nil)
	if !resolved {
		t.Fatal("Resolve was not called; the test does not exercise cancellation during resolution")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run returned %v; want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "BUILD.bazel")); !os.IsNotExist(err) {
		t.Errorf("BUILD.bazel was written after cancellation (stat error: %v)", err)
	}
}

// resolveCancelingTestLanguage generates one base_library rule and cancels a
// context while resolving it, simulating an interrupt after the walk ended.
type resolveCancelingTestLanguage struct {
	mapKindTestLanguage
	cancel   context.CancelFunc
	resolved *bool
}

func (resolveCancelingTestLanguage) GenerateRules(args languagev1.GenerateArgs) languagev1.GenerateResult {
	if args.Rel != "" {
		return languagev1.GenerateResult{}
	}
	return languagev1.GenerateResult{
		Gen:     []*rule.Rule{rule.NewRule("base_library", "generated")},
		Imports: []any{nil},
	}
}

func (l resolveCancelingTestLanguage) Resolve(*config.Config, *resolve.RuleIndex, *repo.RemoteCache, *rule.Rule, any, label.Label) {
	*l.resolved = true
	l.cancel()
}

// cancelingTestLanguage cancels a context when it is asked to generate rules,
// simulating an interrupt in the middle of the walk.
type cancelingTestLanguage struct {
	mapKindTestLanguage
	cancel context.CancelFunc
}

func (l cancelingTestLanguage) GenerateRules(args languagev1.GenerateArgs) languagev1.GenerateResult {
	l.cancel()
	return l.mapKindTestLanguage.GenerateRules(args)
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
