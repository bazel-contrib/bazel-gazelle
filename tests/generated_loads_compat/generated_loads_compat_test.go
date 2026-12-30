package generated_loads_compat_test

import (
	"testing"

	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	languagev1 "github.com/bazelbuild/bazel-gazelle/language"
)

type legacyLanguage struct{ languagev1.Language }

func (legacyLanguage) GenerateRules(languagev1.GenerateArgs) languagev1.GenerateResult {
	return languagev1.GenerateResult{
		Gen:   []*rule.Rule{rule.NewRule("generated", "target")},
		Loads: []rule.LoadInfo{{Name: "//tools:legacy.bzl", Symbols: []string{"generated"}}},
	}
}

func TestV1GeneratedLoadsForwarded(t *testing.T) {
	result, err := compat.LanguageV2(legacyLanguage{}).Generate(t.Context(), language.GenerateArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Loads) != 1 || result.Loads[0].Name != "//tools:legacy.bzl" ||
		len(result.Loads[0].Symbols) != 1 || result.Loads[0].Symbols[0] != "generated" {
		t.Fatalf("loads not forwarded: %v", result.Loads)
	}
}
