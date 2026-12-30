/* Copyright 2018 The Bazel Authors. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package golang

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	gazelleupdate "github.com/bazel-contrib/bazel-gazelle/v2/cmd/gazelle/update"
	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	"github.com/bazel-contrib/bazel-gazelle/v2/label"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"github.com/bazel-contrib/bazel-gazelle/v2/resolve"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	"github.com/bazel-contrib/bazel-gazelle/v2/testtools"
	"github.com/bazel-contrib/bazel-gazelle/v2/walk"
	"github.com/bazelbuild/bazel-gazelle/language/proto"
	"github.com/bazelbuild/bazel-gazelle/repo"
	"github.com/google/go-cmp/cmp"
)

func testLoadConfig() *config.Config {
	c := config.New()
	c.ModuleToApparentName = func(string) string { return "" }
	return c
}

func loadsForTest(c *config.Config, langs []language.Language) []rule.LoadInfo {
	var loads []rule.LoadInfo
	for _, lang := range langs {
		cl := compat.LanguageWithDefaults(lang)
		for _, kind := range cl.Kinds() {
			loads = gazelleupdate.AddKindToLoadList(c, loads, kind)
		}
		loads = append(loads, cl.ApparentLoads(func(string) string { return "" })...)
	}
	return loads
}

func goLoadsForTest(c *config.Config) []rule.LoadInfo {
	var loads []rule.LoadInfo
	for _, kind := range goKinds {
		loads = gazelleupdate.AddKindToLoadList(c, loads, kind)
	}
	return loads
}

func configure(t *testing.T, cext config.Configurer, c *config.Config, rel string, f *rule.File) {
	t.Helper()
	if err := cext.Configure(t.Context(), config.ConfigureArgs{Config: c, Rel: rel, File: f}); err != nil {
		t.Fatal(err)
	}
}

func generate(t *testing.T, lang language.Language, args language.GenerateArgs) language.GenerateResult {
	t.Helper()
	res, err := compat.LanguageWithDefaults(lang).Generate(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func languagesByKind(langs []language.Language) map[string]compat.CompleteLanguage {
	langByKind := map[string]compat.CompleteLanguage{}
	for _, lang := range langs {
		cl := compat.LanguageWithDefaults(lang)
		for _, kind := range cl.Kinds() {
			langByKind[kind.Name] = cl
		}
	}
	return langByKind
}

func ruleIndexForLangs(c *config.Config, langs []language.Language) *resolve.RuleIndex {
	langByKind := languagesByKind(langs)
	var finders []resolve.Finder
	for _, cl := range langByKind {
		finders = append(finders, cl)
	}
	mrslv := func(r *rule.Rule, pkgRel string) resolve.Indexer {
		if cl, ok := langByKind[r.Kind()]; ok {
			return cl
		}
		return nil
	}
	return resolve.NewRuleIndex(mrslv, finders, walk.NewCache(c))
}

func resolveRule(t *testing.T, cl compat.CompleteLanguage, c *config.Config, ix *resolve.RuleIndex, rc *repo.RemoteCache, r *rule.Rule, imports interface{}, from label.Label) {
	t.Helper()
	if err := cl.Resolve(t.Context(), resolve.ResolveArgs{
		Config:      c,
		Index:       ix,
		RemoteCache: rc,
		Rule:        r,
		Imports:     imports,
		From:        from,
	}); err != nil {
		t.Fatal(err)
	}
}

func resolveGoForTest(t *testing.T, gl *goLang, c *config.Config, ix *resolve.RuleIndex, rc *repo.RemoteCache, r *rule.Rule, imports interface{}, from label.Label) {
	t.Helper()
	resolveRule(t, compat.LanguageWithDefaults(gl), c, ix, rc, r, imports, from)
}

func testConfig(t *testing.T, args ...string) (*config.Config, []language.Language, []config.Configurer) {
	// Add a -repo_root argument if none is present. Without this,
	// config.CommonConfigurer will try to auto-detect a WORKSPACE file,
	// which will fail.
	haveRoot := false
	for _, arg := range args {
		if strings.HasPrefix(arg, "-repo_root") {
			haveRoot = true
			break
		}
	}
	if !haveRoot {
		args = append(args, "-repo_root=.")
	}

	cexts := []config.Configurer{
		&config.CommonConfigurer{},
		&walk.Configurer{},
		&resolve.Configurer{},
	}
	langs := []language.Language{proto.NewV2(), NewV2()}
	c := testtools.NewTestConfig(t, cexts, langs, args)
	for _, lang := range langs {
		if cfg, ok := compat.ConfigurerV2(lang); ok {
			cexts = append(cexts, cfg)
		}
	}
	// Call "Configure" in the root directory so that extensions have a chance
	// to initialize.
	for _, cext := range cexts {
		if _, ok := cext.(*resolve.Configurer); ok {
			configure(t, cext, c, "", nil)
		}
	}
	return c, langs, cexts
}

func TestCommandLine(t *testing.T) {
	c, _, _ := testConfig(
		t,
		"-build_tags=foo,bar",
		"-go_prefix=example.com/repo",
		"-go_naming_convention=import_alias",
		"-external=vendored",
		"-repo_root=.")
	gc := getGoConfig(c)
	for _, tag := range []string{"foo", "bar", "gc"} {
		if !gc.genericTags[tag] {
			t.Errorf("expected tag %q to be set", tag)
		}
	}
	if gc.prefix != "example.com/repo" {
		t.Errorf(`got prefix %q; want "example.com/repo"`, gc.prefix)
	}
	if gc.depMode != vendorMode {
		t.Errorf("got dep mode %v; want %v", gc.depMode, vendorMode)
	}
	if gc.goNamingConvention != importAliasNamingConvention {
		t.Errorf("got naming convention %v; want %v", gc.goNamingConvention, importAliasNamingConvention)
	}
}

func TestDirectives(t *testing.T) {
	c, _, cexts := testConfig(t)
	content := []byte(`
# gazelle:build_tags foo,bar
# gazelle:importmap_prefix x
# gazelle:prefix y
# gazelle:go_grpc_compilers abc, def
# gazelle:go_proto_compilers foo, bar
`)
	f, err := rule.LoadData(filepath.FromSlash("test/BUILD.bazel"), "test", content)
	if err != nil {
		t.Fatal(err)
	}
	for _, cext := range cexts {
		configure(t, cext, c, "test", f)
	}
	gc := getGoConfig(c)
	for _, tag := range []string{"foo", "bar", "gc"} {
		if !gc.genericTags[tag] {
			t.Errorf("expected tag %q to be set", tag)
		}
	}
	if gc.prefix != "y" {
		t.Errorf(`got prefix %q; want "y"`, gc.prefix)
	}
	if gc.prefixRel != "test" {
		t.Errorf(`got prefixRel %q; want "test"`, gc.prefixRel)
	}
	if gc.importMapPrefix != "x" {
		t.Errorf(`got importmapPrefix %q; want "x"`, gc.importMapPrefix)
	}
	if gc.importMapPrefixRel != "test" {
		t.Errorf(`got importmapPrefixRel %q; want "test"`, gc.importMapPrefixRel)
	}
	if diff := cmp.Diff([]string{"abc", "def"}, gc.goGrpcCompilers); diff != "" {
		t.Errorf("(-want, +got): %s", diff)
	}
	if diff := cmp.Diff(gc.goProtoCompilers, []string{"foo", "bar"}); diff != "" {
		t.Errorf("(-want, +got): %s", diff)
	}

	subContent := []byte(`
# gazelle:go_grpc_compilers
# gazelle:go_proto_compilers
`)
	f, err = rule.LoadData(filepath.FromSlash("test/sub/BUILD.bazel"), "sub", subContent)
	if err != nil {
		t.Fatal(err)
	}
	for _, cext := range cexts {
		configure(t, cext, c, "test/sub", f)
	}
	gc = getGoConfig(c)
	if diff := cmp.Diff([]string(nil), gc.goGrpcCompilers); diff != "" {
		t.Errorf("(-want, +got): %s", diff)
	}
	if diff := cmp.Diff([]string(nil), gc.goProtoCompilers); diff != "" {
		t.Errorf("(-want, +got): %s", diff)
	}
}

func TestAppendCompilerFlags(t *testing.T) {
	for _, tc := range []struct {
		desc  string
		start []string
		value string
		want  []string
	}{
		{desc: "space separated", value: "-N -l", want: []string{"-N", "-l"}},
		{desc: "single flag", value: "-l", want: []string{"-l"}},
		{desc: "commas are not separators", value: "-Wl,-rpath,/libs", want: []string{"-Wl,-rpath,/libs"}},
		{desc: "quoted flag with spaces", value: `"-extldflags all"`, want: []string{"-extldflags all"}},
		{desc: "appends to existing", start: []string{"-N"}, value: "-l", want: []string{"-N", "-l"}},
		{desc: "empty resets to nil", start: []string{"-N", "-l"}, value: "", want: nil},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, appendCompilerFlags(tc.start, tc.value)); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}
		})
	}
}

func TestCompilerFlagDirectives(t *testing.T) {
	c, _, cexts := testConfig(t)
	// Multiple directives with the same key accumulate; commas within a flag are
	// preserved.
	content := []byte(`
# gazelle:go_gc_goopts -N -l
# gazelle:go_gc_linkopts -s -w
# gazelle:go_copts -DFOO
# gazelle:go_copts -DBAR
# gazelle:go_cppopts -Iinclude
# gazelle:go_cxxopts -std=c++17
# gazelle:go_clinkopts -lm -Wl,--as-needed
`)
	f, err := rule.LoadData(filepath.FromSlash("test/BUILD.bazel"), "test", content)
	if err != nil {
		t.Fatal(err)
	}
	for _, cext := range cexts {
		configure(t, cext, c, "test", f)
	}
	gc := getGoConfig(c)
	for _, tc := range []struct {
		name string
		got  []string
		want []string
	}{
		{"gc_goopts", gc.gcGoopts, []string{"-N", "-l"}},
		{"gc_linkopts", gc.gcLinkopts, []string{"-s", "-w"}},
		{"copts accumulates across directives", gc.copts, []string{"-DFOO", "-DBAR"}},
		{"cppopts", gc.cppopts, []string{"-Iinclude"}},
		{"cxxopts", gc.cxxopts, []string{"-std=c++17"}},
		{"clinkopts keeps comma flag", gc.clinkopts, []string{"-lm", "-Wl,--as-needed"}},
	} {
		if diff := cmp.Diff(tc.want, tc.got); diff != "" {
			t.Errorf("%s (-want, +got): %s", tc.name, diff)
		}
	}

	// A child directory inherits the parent's values and appends to them.
	cf, err := rule.LoadData(filepath.FromSlash("test/child/BUILD.bazel"), "test/child", []byte("\n# gazelle:go_gc_goopts -m\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cext := range cexts {
		configure(t, cext, c, "test/child", cf)
	}
	if diff := cmp.Diff([]string{"-N", "-l", "-m"}, getGoConfig(c).gcGoopts); diff != "" {
		t.Errorf("child append gc_goopts (-want, +got): %s", diff)
	}

	// An empty value resets a directive without touching the others.
	sf, err := rule.LoadData(filepath.FromSlash("test/sub/BUILD.bazel"), "test/sub", []byte("\n# gazelle:go_gc_goopts\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cext := range cexts {
		configure(t, cext, c, "test/sub", sf)
	}
	gc = getGoConfig(c)
	if diff := cmp.Diff([]string(nil), gc.gcGoopts); diff != "" {
		t.Errorf("gc_goopts after reset (-want, +got): %s", diff)
	}
	if diff := cmp.Diff([]string{"-s", "-w"}, gc.gcLinkopts); diff != "" {
		t.Errorf("gc_linkopts should survive gc_goopts reset (-want, +got): %s", diff)
	}
}

func TestVendorConfig(t *testing.T) {
	c, _, cexts := testConfig(t)
	gc := getGoConfig(c)
	gc.prefix = "example.com/repo"
	gc.prefixRel = ""
	gc.importMapPrefix = "bad-importmap-prefix"
	gc.importMapPrefixRel = ""
	for _, cext := range cexts {
		configure(t, cext, c, "x/vendor", nil)
	}
	gc = getGoConfig(c)
	if gc.prefix != "" {
		t.Errorf(`prefix: got %q; want ""`, gc.prefix)
	}
	if gc.prefixRel != "x/vendor" {
		t.Errorf(`prefixRel: got %q; want "x/vendor"`, gc.prefixRel)
	}
	if gc.importMapPrefix != "example.com/repo/x/vendor" {
		t.Errorf(`importMapPrefix: got %q; want "example.com/repo/x/vendor"`, gc.importMapPrefix)
	}
	if gc.importMapPrefixRel != "x/vendor" {
		t.Errorf(`importMapPrefixRel: got %q; want "x/vendor"`, gc.importMapPrefixRel)
	}
}

func TestInferProtoMode(t *testing.T) {
	c, _, cexts := testConfig(t)
	for _, tc := range []struct {
		desc, rel, content string
		old                proto.Mode
		explicit           bool
		want               proto.Mode
	}{
		{
			desc: "default_empty",
			old:  proto.DefaultMode,
			want: proto.DefaultMode,
		}, {
			desc: "default_to_legacy",
			old:  proto.DefaultMode,
			content: `
load("@io_bazel_rules_go//proto:go_proto_library.bzl", "go_proto_library")

go_proto_library(
    name = "foo_proto",
)
`,
			want: proto.LegacyMode,
		}, {
			desc: "default_to_disable",
			old:  proto.DefaultMode,
			content: `
load("@some_repo//:custom.bzl", "go_proto_library")
`,
			want: proto.DisableMode,
		}, {
			desc: "vendor_disable",
			old:  proto.DefaultMode,
			rel:  "vendor",
			want: proto.DisableMode,
		}, {
			desc:     "explicit_override_legacy",
			old:      proto.DefaultMode,
			explicit: true,
			content: `
load("@io_bazel_rules_go//proto:go_proto_library.bzl", "go_proto_library")
`,
			want: proto.DefaultMode,
		}, {
			desc:     "explicit_override_vendor",
			old:      proto.DefaultMode,
			explicit: true,
			rel:      "vendor",
			want:     proto.DefaultMode,
		}, {
			desc:     "disable_override_legacy",
			old:      proto.DisableMode,
			explicit: false,
			content: `
load("@io_bazel_rules_go//proto:go_proto_library.bzl", "go_proto_library")
`,
			want: proto.DisableMode,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			c := c.Clone()
			pc := proto.GetProtoConfig(c)
			pc.Mode = tc.old
			pc.ModeExplicit = tc.explicit
			var f *rule.File
			if tc.content != "" {
				var err error
				f, err = rule.LoadData(path.Join(tc.rel, "BUILD.bazel"), tc.rel, []byte(tc.content))
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, cext := range cexts {
				configure(t, cext, c, tc.rel, f)
			}
			pc = proto.GetProtoConfig(c)
			if pc.Mode != tc.want {
				t.Errorf("got %v; want %v", pc.Mode, tc.want)
			}
		})
	}
}

func TestPrefixFallback(t *testing.T) {
	c, _, cexts := testConfig(t)
	for _, tc := range []struct {
		desc, content, want string
	}{
		{
			desc: "go_prefix",
			content: `
go_prefix("example.com/repo")
`,
			want: "example.com/repo",
		}, {
			desc: "gazelle",
			content: `
gazelle(
    name = "gazelle",
    prefix = "example.com/repo",
)
`,
			want: "example.com/repo",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			f, err := rule.LoadData("BUILD.bazel", "", []byte(tc.content))
			if err != nil {
				t.Fatal(err)
			}
			for _, cext := range cexts {
				configure(t, cext, c, "x", f)
			}
			gc := getGoConfig(c)
			if !gc.prefixSet {
				t.Fatalf("prefix not set")
			}
			if gc.prefix != tc.want {
				t.Errorf("prefix: want %q; got %q", gc.prefix, tc.want)
			}
			if gc.prefixRel != "x" {
				t.Errorf("rel: got %q; want %q", gc.prefixRel, "x")
			}
		})
	}
}

func TestRepositoryConfigInputs(t *testing.T) {
	for _, tc := range []struct {
		name, source, importpath, prefix, build string
		want                                    []string
	}{
		{"external", "lib.go", "example.com/dep/pkg", "", "", []string{"example.com/dep/pkg"}},
		{"unknown", "lib.go", "unknown.dev/pkg", "", "", []string{"unknown.dev/pkg"}},
		{"no_internal_packages", "lib.go", "fmt", "", "", nil},
		{"visibility", "internal/lib/lib.go", "fmt", "", "", []string{"example.com/consumer"}},
		{"prefix_override", "internal/lib/lib.go", "fmt", "", "# gazelle:prefix example.com/consumer/child\n", []string{"example.com/consumer"}},
		{
			"internal_module", "lib.go", "fmt", "example.com/consumer/internal/submodule", "",
			[]string{"example.com/consumer", "example.com/consumer/internal/submodule"},
		},
		{
			"package_visibility", "lib.go", "fmt", "example.com/consumer/internal/submodule",
			"# gazelle:go_naming_convention go_default_library\npackage(default_visibility = [\"//visibility:public\"])\n",
			nil,
		},
		{
			"alias_visibility", "lib.go", "fmt", "example.com/consumer/internal/submodule",
			"# gazelle:go_naming_convention import_alias\npackage(default_visibility = [\"//visibility:public\"])\n",
			[]string{"example.com/consumer", "example.com/consumer/internal/submodule"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := tc.prefix
			if prefix == "" {
				prefix = "example.com/consumer"
			}
			dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
				{Path: "MODULE.bazel"},
				{Path: "BUILD.bazel", Content: tc.build},
				{Path: tc.source, Content: "package lib\nimport _ \"" + tc.importpath + "\"\n"},
				{Path: "repos.WORKSPACE", Content: fmt.Sprintf(`go_repository(name = "consumer", importpath = %q)
go_repository(name = "dep", importpath = "example.com/dep")
go_repository(name = "child", importpath = "example.com/consumer/child")
`, prefix)},
			})
			defer cleanup()
			inputsPath := filepath.Join(dir, ".config_inputs")
			if err := gazelleupdate.Run(t.Context(), []language.Language{proto.NewV2(), NewV2()}, dir, []string{
				"-go_repository_mode", "-go_prefix=" + prefix, "-external=static",
				"-repo_config=" + filepath.Join(dir, "repos.WORKSPACE"), "-go_repository_config_inputs=" + inputsPath,
			}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(inputsPath)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.Join(tc.want, "\n"); string(data) != want {
				t.Fatalf("configuration inputs = %q, want %q", data, want)
			}
		})
	}
}

func TestSplitValue(t *testing.T) {
	for _, tc := range []struct {
		value string
		parts []string
	}{
		{
			value: "\t foo, bar \t",
			parts: []string{"foo", "bar"},
		},
		{
			value: " foo ",
			parts: []string{"foo"},
		},
	} {
		parts := splitValue(tc.value)
		if diff := cmp.Diff(tc.parts, parts); diff != "" {
			t.Errorf("(-want, +got): %s", diff)
		}

	}
}

func TestConfigureReusesUnchangedGoConfig(t *testing.T) {
	c := testLoadConfig()
	parent := newGoConfig()
	c.Exts[goName] = parent
	parent.moduleMode = true
	gl := &goLang{}
	child := c.Clone()
	if err := gl.Configure(t.Context(), config.ConfigureArgs{Config: child, Rel: "child"}); err != nil {
		t.Fatal(err)
	}
	if getGoConfig(child) != parent {
		t.Fatal("unchanged child did not reuse parent config")
	}
	changed := c.Clone()
	file := rule.EmptyFile("BUILD.bazel", "child")
	file.Directives = []rule.Directive{{Key: "go_visibility", Value: "//visibility:private"}}
	if err := gl.Configure(t.Context(), config.ConfigureArgs{Config: changed, Rel: "child", File: file}); err != nil {
		t.Fatal(err)
	}
	if getGoConfig(changed) == parent {
		t.Fatal("changed child reused parent config")
	}
	if len(parent.goVisibility) != 0 {
		t.Fatal("child changed parent config")
	}
}

func TestConfigureChildModuleWithoutParentPrefix(t *testing.T) {
	c := testLoadConfig()
	c.RepoRoot = t.TempDir()
	if err := os.Mkdir(filepath.Join(c.RepoRoot, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.RepoRoot, "child", "go.mod"), []byte("module example.com/child\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	parent := newGoConfig()
	parent.moduleMode = true
	c.Exts[goName] = parent
	child := c.Clone()
	err := (&goLang{}).Configure(t.Context(), config.ConfigureArgs{Config: child, Rel: "child", File: rule.EmptyFile("BUILD.bazel", "child")})
	if err != nil {
		t.Fatal(err)
	}
	if gc := getGoConfig(child); gc == parent || gc.prefix != "example.com/child" {
		t.Fatalf("child config = %+v", gc)
	}
}
