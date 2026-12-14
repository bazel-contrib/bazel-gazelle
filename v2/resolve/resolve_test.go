package resolve

import (
	"fmt"
	"testing"

	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	"github.com/bazel-contrib/bazel-gazelle/v2/label"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	"github.com/google/go-cmp/cmp"
)

func TestFindRuleWithOverride_ParentTraversal(t *testing.T) {
	rootCfg := getConfig(t, "", []rule.Directive{
		{Key: "resolve", Value: "go go github.com/root/repo @com_example//root:replacement"},
		{Key: "resolve_regexp", Value: "go ^github.com/root/(.*)$ @com_example//regexp:replacement"},
	}, nil)

	childCfg := getConfig(t, "child/rel", []rule.Directive{
		{Key: "resolve", Value: "go github.com/child/repo //some/local/child:replacement"},
		{Key: "resolve_regexp", Value: "go ^github.com/child/(.*)$ relative/child/regexp"},
	}, rootCfg)

	secondChildCfg := getConfig(t, "second/child/rel", nil, rootCfg)

	dualResolveRegexpCfg := getConfig(t, "dual/resolve/regexp", []rule.Directive{
		{Key: "resolve_regexp", Value: "go ^github.com/foo/(.*)$ @com_example//$1:replacement"},
	}, rootCfg)

	multipleExpDualResolveRegexpCfg := getConfig(t, "multi/dual/resolve/regexp", []rule.Directive{
		{Key: "resolve_regexp", Value: "go ^github.com/foo/(.*)/(.*)$ @com_example//$1/bar_sub_dir/$2:replacement"},
	}, rootCfg)

	nonCapturedRegexpCfg := getConfig(t, "", []rule.Directive{
		{Key: "resolve_regexp", Value: "py github.com/\\.* @com_example//regexp:no_replacement"},
	}, nil)

	tests := []struct {
		name       string
		cfg        *config.Config
		importSpec ImportSpec
		lang       string
		want       label.Label
		wantFound  bool
	}{
		{
			name:       "Child exact match",
			cfg:        childCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/child/repo"},
			lang:       "go",
			want:       getTestLabel(t, "//some/local/child:replacement"),
			wantFound:  true,
		},
		{
			name:       "Child regexp match",
			cfg:        childCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/child/other"},
			lang:       "go",
			want:       getTestLabel(t, "//child/rel:relative/child/regexp"),
			wantFound:  true,
		},
		{
			name:       "Root exact match from child",
			cfg:        childCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/root/repo"},
			lang:       "go",
			want:       getTestLabel(t, "@com_example//root:replacement"),
			wantFound:  true,
		},
		{
			name:       "Root regexp match from child",
			cfg:        childCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/root/some"},
			lang:       "go",
			want:       getTestLabel(t, "@com_example//regexp:replacement"),
			wantFound:  true,
		},
		{
			name:       "No match in child or root",
			cfg:        childCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/nonexistent/repo"},
			lang:       "go",
			want:       label.NoLabel,
			wantFound:  false,
		},
		{
			name:       "Second child does not find child directive",
			cfg:        secondChildCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/child/repo"},
			lang:       "go",
			want:       label.NoLabel,
			wantFound:  false,
		},
		{
			name:       "Second child finds root directive",
			cfg:        secondChildCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/root/repo"},
			lang:       "go",
			want:       getTestLabel(t, "@com_example//root:replacement"),
			wantFound:  true,
		},
		{
			name:       "Target resolves to label populated by regexp",
			cfg:        dualResolveRegexpCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/foo/foo_package"},
			lang:       "go",
			want:       getTestLabel(t, "@com_example//foo_package:replacement"),
			wantFound:  true,
		},
		{
			name:       "Target resolves to label populated by multiple captured regexp",
			cfg:        multipleExpDualResolveRegexpCfg,
			importSpec: ImportSpec{Lang: "go", Imp: "github.com/foo/foo_package/baz"},
			lang:       "go",
			want:       getTestLabel(t, "@com_example//foo_package/bar_sub_dir/baz:replacement"),
			wantFound:  true,
		},
		{
			name:       "Target resolves to label populated by the configuration with no captured regex",
			cfg:        nonCapturedRegexpCfg,
			importSpec: ImportSpec{Lang: "py", Imp: "github.com/root/repo"},
			lang:       "py",
			want:       getTestLabel(t, "@com_example//regexp:no_replacement"),
			wantFound:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := FindRuleWithOverride(tt.cfg, tt.importSpec, tt.lang)
			if found != tt.wantFound {
				t.Fatalf("FindRuleWithOverride() found = %v, wantFound %v", found, tt.wantFound)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("FindRuleWithOverride() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFindRuleWithOverride_RepeatedLookups(t *testing.T) {
	cfg := getConfig(t, "", []rule.Directive{
		{Key: "resolve_regexp", Value: "go ^github.com/foo/(.*)$ @com_example//$1:replacement"},
	}, nil)

	for i := 0; i < 3; i++ {
		got, found := FindRuleWithOverride(cfg, ImportSpec{Lang: "go", Imp: "github.com/foo/bar"}, "go")
		if !found {
			t.Fatalf("lookup %d: found = false, want true", i)
		}
		if diff := cmp.Diff(getTestLabel(t, "@com_example//bar:replacement"), got); diff != "" {
			t.Errorf("lookup %d mismatch (-want +got):\n%s", i, diff)
		}

		got, found = FindRuleWithOverride(cfg, ImportSpec{Lang: "go", Imp: "github.com/other/bar"}, "go")
		if found {
			t.Fatalf("lookup %d: found = true for a non-matching import, want false (got %v)", i, got)
		}
	}
}

// A miss cached for a parent configuration must not hide a regexp override that
// a child directory adds, and a hit cached for a child must not leak to the parent.
func TestFindRuleWithOverride_CacheIsPerConfig(t *testing.T) {
	rootCfg := getConfig(t, "", []rule.Directive{
		{Key: "resolve_regexp", Value: "go ^github.com/root/(.*)$ @com_example//root:replacement"},
	}, nil)
	childCfg := getConfig(t, "child", []rule.Directive{
		{Key: "resolve_regexp", Value: "go ^github.com/child/(.*)$ @com_example//child:replacement"},
	}, rootCfg)
	imp := ImportSpec{Lang: "go", Imp: "github.com/child/pkg"}

	if _, found := FindRuleWithOverride(rootCfg, imp, "go"); found {
		t.Fatal("root config: found = true, want false")
	}
	got, found := FindRuleWithOverride(childCfg, imp, "go")
	if !found {
		t.Fatal("child config: found = false, want true after a cached miss in the root config")
	}
	if diff := cmp.Diff(getTestLabel(t, "@com_example//child:replacement"), got); diff != "" {
		t.Errorf("child config mismatch (-want +got):\n%s", diff)
	}
	if _, found := FindRuleWithOverride(rootCfg, imp, "go"); found {
		t.Fatal("root config after child lookup: found = true, want false")
	}
}

// The import language of the lookup is part of the cache key.
func TestFindRuleWithOverride_CacheKeyIncludesLang(t *testing.T) {
	cfg := getConfig(t, "", []rule.Directive{
		{Key: "resolve_regexp", Value: "go py ^github.com/foo$ @com_example//foo:py_only"},
	}, nil)
	imp := ImportSpec{Lang: "go", Imp: "github.com/foo"}

	for i := 0; i < 2; i++ {
		if _, found := FindRuleWithOverride(cfg, imp, "go"); found {
			t.Fatalf("round %d: lang go: found = true, want false", i)
		}
		got, found := FindRuleWithOverride(cfg, imp, "py")
		if !found {
			t.Fatalf("round %d: lang py: found = false, want true", i)
		}
		if diff := cmp.Diff(getTestLabel(t, "@com_example//foo:py_only"), got); diff != "" {
			t.Errorf("round %d: lang py mismatch (-want +got):\n%s", i, diff)
		}
	}
}

func BenchmarkFindRuleWithOverride(b *testing.B) {
	directives := make([]rule.Directive, 0, 100)
	for i := 0; i < 100; i++ {
		directives = append(directives, rule.Directive{
			Key:   "resolve_regexp",
			Value: fmt.Sprintf("py ^pkg%d\\. @pypi//pkg%d", i, i),
		})
	}
	cfg := getConfig(b, "", directives, nil)
	imps := []ImportSpec{
		{Lang: "py", Imp: "typing"},
		{Lang: "py", Imp: "pytest"},
		{Lang: "py", Imp: "pkg7.mod"},
		{Lang: "py", Imp: "json"},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		FindRuleWithOverride(cfg, imps[i%len(imps)], "py")
	}
}

func getConfig(t testing.TB, path string, directives []rule.Directive, parent *config.Config) *config.Config {
	cfg := &config.Config{
		Exts: map[string]interface{}{},
	}
	configurer := &Configurer{}

	if parent != nil {
		cfg.Exts[resolveName] = parent.Exts[resolveName]
	}

	if err := configurer.Configure(t.Context(), config.ConfigureArgs{
		Config: cfg,
		Rel:    path,
		File:   &rule.File{Directives: directives},
	}); err != nil {
		t.Fatal(err)
	}
return cfg
}

func getTestLabel(t *testing.T, str string) label.Label {
	l, err := label.Parse(str)
	if err != nil {
		t.Fatal(err)
	}
	return l
}
