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
	"runtime"
	"strings"
	"testing"

	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"github.com/bazel-contrib/bazel-gazelle/v2/merger"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	"github.com/bazel-contrib/bazel-gazelle/v2/walk"
	bzl "github.com/bazel-contrib/buildtools/v10/build"
	"github.com/bazelbuild/bazel-gazelle/language/proto"
	"github.com/bazelbuild/rules_go/go/tools/bazel"
	"github.com/google/go-cmp/cmp"
)

func TestGenerateRules(t *testing.T) {
	testdataDir := "testdata"
	if runtime.GOOS == "windows" {
		var err error
		testdataDir, err = bazel.NewTmpDir("testdata")
		if err != nil {
			t.Fatal(err)
		}
		files, _ := bazel.ListRunfiles()
		parent := "language/go/testdata"
		for _, rf := range files {
			rel, err := filepath.Rel(parent, rf.ShortPath)
			if err != nil {
				continue
			}
			if strings.HasPrefix(rel, "..") {
				// make sure we're not moving around file that we're not interested in
				continue
			}
			newPath := filepath.FromSlash(path.Join(testdataDir, rel))
			if err := os.MkdirAll(filepath.FromSlash(filepath.Dir(newPath)), os.ModePerm); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.FromSlash(rf.Path), newPath); err != nil {
				t.Fatal(err)
			}
		}
	}

	c, langs, cexts := testConfig(
		t,
		"-build_file_name=BUILD.old",
		"-go_prefix=example.com/repo",
		"-repo_root="+testdataDir)

	// runfiles are symbolic links, which we need Walk to follow.
	content := []byte(`
# gazelle:follow **
`)
	f, err := rule.LoadData(filepath.FromSlash("BUILD.config"), "config", content)
	if err != nil {
		t.Fatal(err)
	}
	for _, cext := range cexts {
		configure(t, cext, c, "", f)
	}

	loads := loadsForTest(c, langs)
	var testsFound int
	cache := walk.NewCache(c)
	err = walk.Walk(t.Context(), c, cexts, cache, []string{testdataDir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		dir := args.Dir
		rel := args.Rel
		c := args.Config
		oldFile := args.File
		subdirs := args.Subdirs
		regularFiles := args.RegularFiles
		genFiles := args.GenFiles
		t.Run(rel, func(t *testing.T) {
			var empty, gen []*rule.Rule
			for _, lang := range langs {
				res := generate(t, lang, language.GenerateArgs{
					Config:       c,
					Dir:          dir,
					Rel:          rel,
					File:         oldFile,
					Subdirs:      subdirs,
					RegularFiles: regularFiles,
					GenFiles:     genFiles,
					OtherEmpty:   empty,
					OtherGen:     gen,
					Cache:        cache,
				})
				empty = append(empty, res.Empty...)
				gen = append(gen, res.Gen...)
			}
			isTest := false
			for _, name := range regularFiles {
				if name == "BUILD.want" {
					isTest = true
					break
				}
			}
			if !isTest {
				// GenerateRules may have side effects, so we need to run it, even if
				// there's no test.
				return
			}
			testsFound += 1
			f := rule.EmptyFile("test", "")
			for _, r := range gen {
				r.Insert(f)
			}
			convertImportsAttrs(f)
			merger.NewLoadFixer(loads).Fix(f)
			f.Sync()
			got := string(bzl.Format(f.File))
			wantPath := filepath.Join(dir, "BUILD.want")
			wantBytes, err := os.ReadFile(wantPath)
			if err != nil {
				t.Fatalf("error reading %s: %v", wantPath, err)
			}
			want := string(wantBytes)
			want = strings.ReplaceAll(want, "\r\n", "\n")
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}
		})
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Avoid spurious success if we fail to find any tests.
	if testsFound == 0 {
		t.Error("No rule generation tests were found")
	}
}

func TestGenerateRulesEmpty(t *testing.T) {
	c, langs, _ := testConfig(t, "-go_prefix=example.com/repo")
	goLang := langs[1].(*goLang)
	cache := walk.NewCache(c)
	res, err := goLang.Generate(t.Context(), language.GenerateArgs{
		Config: c,
		Dir:    "./foo",
		Rel:    "foo",
		Cache:  cache,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Gen) > 0 {
		t.Errorf("got %d generated rules; want 0", len(res.Gen))
	}
	f := rule.EmptyFile("test", "")
	for _, r := range res.Empty {
		r.Insert(f)
	}
	f.Sync()
	got := strings.TrimSpace(string(bzl.Format(f.File)))
	want := strings.TrimSpace(`
filegroup(name = "go_default_library_protos")

go_proto_library(name = "foo_go_proto")

go_library(name = "foo")

go_binary(name = "foo")

go_test(name = "foo_test")
`)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Test that no data attribute is added for an empty testdata subdirectory
func TestGenerateRulesEmptyTestdata(t *testing.T) {
	dir, err := bazel.NewTmpDir("example")
	if err != nil {
		t.Fatal(err)
	}

	// Create an empty testdata subdirectory
	testdataDir := filepath.Join(dir, "testdata")
	if err := os.Mkdir(testdataDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create a test file in the example directory
	testFile := filepath.Join(dir, "example_test.go")
	testContent := []byte(`package example

import "testing"

func TestExample(t *testing.T) {
	t.Log("test")
}
`)
	if err := os.WriteFile(testFile, testContent, 0644); err != nil {
		t.Fatal(err)
	}

	c, langs, cexts := testConfig(t, "-go_prefix=example.com/repo", "-repo_root="+dir)
	goLang := langs[1].(*goLang)

	cache := walk.NewCache(c)
	err = walk.Walk(t.Context(), c, cexts, cache, []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		res, err := goLang.Generate(t.Context(), language.GenerateArgs{
			Config:       c,
			Dir:          dir,
			Rel:          "",
			Subdirs:      []string{"testdata"},
			RegularFiles: []string{"example_test.go"},
			Cache:        cache,
		})
		if err != nil {
			t.Fatal(err)
		}

		// Find the go_test rule
		var testRule *rule.Rule
		for _, r := range res.Gen {
			if r.Kind() == "go_test" {
				testRule = r
				break
			}
		}

		if testRule == nil {
			t.Fatal("expected a go_test rule to be generated")
		}

		// Verify that no data attribute was added
		if data := testRule.Attr("data"); data != nil {
			t.Errorf("expected no data attribute for empty testdata subdirectory, but got: %v", data)
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGenerateRulesEmptyLegacyProto(t *testing.T) {
	c, langs, _ := testConfig(t, "-proto=legacy")
	goLang := langs[len(langs)-1].(*goLang)
	cache := walk.NewCache(c)
	res, err := goLang.Generate(t.Context(), language.GenerateArgs{
		Config: c,
		Dir:    "./foo",
		Rel:    "foo",
		Cache:  cache,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.Empty {
		if kind := e.Kind(); kind == "proto_library" || kind == "go_proto_library" {
			t.Errorf("deleted rule %s ; should not delete in legacy proto mode", kind)
		}
	}
}

func TestGenerateRulesEmptyPackageProto(t *testing.T) {
	c, langs, _ := testConfig(t, "-proto=package", "-go_prefix=example.com/repo")
	cache := walk.NewCache(c)
	oldContent := []byte(`
proto_library(
    name = "dead_proto",
    srcs = ["dead.proto"],
)
`)
	old, err := rule.LoadData("BUILD.bazel", "", oldContent)
	if err != nil {
		t.Fatal(err)
	}
	var empty []*rule.Rule
	for _, lang := range langs {
		res := generate(t, lang, language.GenerateArgs{
			Config:     c,
			Dir:        "./foo",
			Rel:        "foo",
			File:       old,
			OtherEmpty: empty,
			Cache:      cache,
		})
		empty = append(empty, res.Empty...)
	}
	f := rule.EmptyFile("test", "")
	for _, r := range empty {
		r.Insert(f)
	}
	f.Sync()
	got := strings.TrimSpace(string(bzl.Format(f.File)))
	want := strings.TrimSpace(`
proto_library(name = "dead_proto")

go_proto_library(name = "dead_go_proto")

filegroup(name = "go_default_library_protos")

go_proto_library(name = "foo_go_proto")

go_library(name = "foo")

go_binary(name = "foo")

go_test(name = "foo_test")
`)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestGenerateRulesPrebuiltGoProtoRules(t *testing.T) {
	for _, protoFlag := range []string{
		"-proto=default",
		"-proto=package",
	} {
		t.Run("with flag: "+protoFlag, func(t *testing.T) {
			c, langs, _ := testConfig(t, protoFlag)
			cache := walk.NewCache(c)
			goLang := langs[len(langs)-1].(*goLang)

			res, err := goLang.Generate(t.Context(), language.GenerateArgs{
				Config:   c,
				Dir:      "./foo",
				Rel:      "foo",
				OtherGen: prebuiltProtoRules(),
				Cache:    cache,
			})
			if err != nil {
				t.Fatal(err)
			}

			if len(res.Gen) != 0 {
				t.Errorf("got %d generated rules; want 0", len(res.Gen))
			}
			f := rule.EmptyFile("test", "")
			for _, r := range res.Gen {
				r.Insert(f)
			}
			f.Sync()
			got := strings.TrimSpace(string(bzl.Format(f.File)))
			want := strings.TrimSpace(`
		`)
			if got != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// Test generated files that have been consumed by other rules should not be
// added to the go_default_library rule
func TestConsumedGenFiles(t *testing.T) {
	c := &config.Config{
		Exts: make(map[string]interface{}),
	}
	args := language.GenerateArgs{
		RegularFiles: []string{"regular.go"},
		GenFiles:     []string{"mocks.go"},
		Config:       c,
		Cache:        walk.NewCache(c),
	}
	otherRule := rule.NewRule("go_library", "go_mock_library")
	otherRule.SetAttr("srcs", []string{"mocks.go"})
	args.OtherGen = append(args.OtherGen, otherRule)

	gl := &goLang{
		goPkgRels: make(map[string]bool),
	}
	if err := gl.Configure(t.Context(), config.ConfigureArgs{Config: args.Config, Rel: "", File: nil}); err != nil {
		t.Fatal(err)
	}
	res, err := gl.Generate(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	got := res.Gen[0].AttrStrings("srcs")
	want := []string{"regular.go"}
	if len(got) != len(want) || got[0] != want[0] {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Test visibility attribute is only set if no default visibility is provided
// by the file or other rules.
func TestShouldSetVisibility(t *testing.T) {
	if !shouldSetVisibility(language.GenerateArgs{}) {
		t.Error("got 'False' for shouldSetVisibility with default args; expected 'True'")
	}

	if !shouldSetVisibility(language.GenerateArgs{
		File: rule.EmptyFile("path", "pkg"),
	}) {
		t.Error("got 'False' for shouldSetVisibility with empty file; expected 'True'")
	}

	fileWithDefaultVisibile, _ := rule.LoadData("path", "pkg", []byte(`package(default_visibility = "//src:__subpackages__")`))
	if shouldSetVisibility(language.GenerateArgs{
		File: fileWithDefaultVisibile,
	}) {
		t.Error("got 'True' for shouldSetVisibility with file with default visibility; expected 'False'")
	}

	defaultVisibilityRule := rule.NewRule("package", "")
	defaultVisibilityRule.SetAttr("default_visibility", []string{"//src:__subpackages__"})
	if shouldSetVisibility(language.GenerateArgs{
		OtherGen: []*rule.Rule{defaultVisibilityRule},
	}) {
		t.Error("got 'True' for shouldSetVisibility with rule defining a default visibility; expected 'False'")
	}
}

func prebuiltProtoRules() []*rule.Rule {
	protoRule := rule.NewRule("proto_library", "foo_proto")
	protoRule.SetAttr("srcs", []string{"foo.proto"})
	protoRule.SetAttr("visibility", []string{"//visibility:public"})
	protoRule.SetPrivateAttr(proto.PackageKey,
		proto.Package{
			Name: "foo",
			Files: map[string]proto.FileInfo{
				"foo.proto": {},
			},
			Imports: map[string]bool{},
			Options: map[string]string{},
		},
	)

	goProtoRule := rule.NewRule("go_proto_library", "foo_go_proto")
	goProtoRule.SetAttr("compilers", []string{"@io_bazel_rules_go//proto:go_proto"})
	goProtoRule.SetAttr("importpath", "hello/world/foo")
	goProtoRule.SetAttr("proto", ":foo_proto")
	protoRule.SetAttr("visibility", []string{"//visibility:public"})

	return []*rule.Rule{protoRule, goProtoRule}
}

// convertImportsAttrs copies private attributes to regular attributes, which
// will later be written out to build files. This allows tests to check the
// values of private attributes with simple string comparison.
func convertImportsAttrs(f *rule.File) {
	for _, r := range f.Rules {
		v := r.PrivateAttr(gazelleImportsKey)
		if v != nil {
			r.SetAttr(gazelleImportsKey, v)
		}
	}
}

func TestProtoLibraryCompilers(t *testing.T) {
	for _, tc := range []struct {
		desc          string
		moduleContent string
		rulesGoName   string
	}{
		{
			desc:        "workspace_fallback",
			rulesGoName: "io_bazel_rules_go",
		},
		{
			desc: "bzlmod_default_apparent_name",
			moduleContent: `bazel_dep(name = "rules_go", version = "0.60.0")
`,
			rulesGoName: "rules_go",
		},
		{
			desc: "bzlmod_custom_repo_name",
			moduleContent: `bazel_dep(name = "rules_go", version = "0.60.0", repo_name = "my_rules_go")
`,
			rulesGoName: "my_rules_go",
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			dir := t.TempDir()
			if tc.moduleContent != "" {
				if err := os.WriteFile(filepath.Join(dir, "MODULE.bazel"), []byte(tc.moduleContent), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			svcDir := filepath.Join(dir, "svc")
			if err := os.MkdirAll(svcDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(svcDir, "svc.proto"), []byte(`
syntax = "proto2";
option go_package = "example.com/repo/svc";
service S {}
`), 0o644); err != nil {
				t.Fatal(err)
			}

			c, langs, cexts := testConfig(t,
				"-go_prefix=example.com/repo",
				"-repo_root="+dir)
			for _, cext := range cexts {
				configure(t, cext, c, "", nil)
			}

			var got []string
			cache := walk.NewCache(c)
			err := walk.Walk(t.Context(), c, cexts, cache, []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
				var empty, gen []*rule.Rule
				for _, lang := range langs {
					res := generate(t, lang, language.GenerateArgs{
						Config:       args.Config,
						Dir:          args.Dir,
						Rel:          args.Rel,
						File:         args.File,
						Subdirs:      args.Subdirs,
						RegularFiles: args.RegularFiles,
						GenFiles:     args.GenFiles,
						OtherEmpty:   empty,
						OtherGen:     gen,
						Cache:        cache,
					})
					empty = append(empty, res.Empty...)
					gen = append(gen, res.Gen...)
				}
				for _, r := range gen {
					if r.Kind() == "go_proto_library" {
						got = r.AttrStrings("compilers")
					}
				}
				return walk.WalkFuncResult{}, nil
			})
			if err != nil {
				t.Fatal(err)
			}

			want := []string{
				fmt.Sprintf("@%s//proto:go_proto", tc.rulesGoName),
				fmt.Sprintf("@%s//proto:go_grpc_v2", tc.rulesGoName),
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("(-want, +got):\n%s", diff)
			}
		})
	}
}

func TestGoPlatformsConstraints(t *testing.T) {
	const prefix = "@io_bazel_rules_go//go/platform:"
	for _, tc := range []struct {
		name, expr, goos, goarch, cgoExpr string
		os, arch, pairs                   []string
		generic                           bool
	}{
		{name: "generic", generic: true},
		{name: "linux excludes android", expr: "linux", os: []string{"linux"}},
		{name: "darwin excludes ios", expr: "darwin", os: []string{"darwin"}},
		{name: "unix excludes other unixes", expr: "unix", os: []string{"linux", "darwin"}},
		{name: "non-windows", expr: "!windows", os: []string{"linux", "darwin"}},
		{name: "exact excluded pair", expr: "darwin && amd64"},
		{name: "architecture", expr: "amd64", arch: []string{"amd64"}},
		{name: "shared architecture", expr: "arm64", arch: []string{"arm64"}},
		{name: "excluded architecture", expr: "386"},
		{name: "exact linux amd64", expr: "linux && amd64", pairs: []string{"linux_amd64"}},
		{name: "exact linux arm64", expr: "linux && arm64", pairs: []string{"linux_arm64"}},
		{name: "explicit architecture union", expr: "linux && (amd64 || arm64)", pairs: []string{"linux_amd64", "linux_arm64"}},
		{name: "linux filename", goos: "linux", os: []string{"linux"}},
		{name: "unsupported filename", goos: "windows"},
		{name: "excluded pair filename", goos: "darwin", goarch: "amd64"},
		{name: "pair filename", goos: "linux", goarch: "amd64", pairs: []string{"linux_amd64"}},
		{name: "negation", expr: "!linux", os: []string{"darwin"}},
		{name: "cgo OS flags", cgoExpr: "linux", os: []string{"linux"}},
		{name: "cgo flags", cgoExpr: "linux && arm64", pairs: []string{"linux_arm64"}},
		{name: "cgo intersects source", expr: "darwin", cgoExpr: "linux"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := testConfig(t, "-go_platforms=linux_amd64,linux_arm64,darwin_arm64")
			parseTags := func(expr string) *buildTags {
				if expr == "" {
					return nil
				}
				tags, err := readTagsFromContent([]byte("//go:build " + expr + "\n\npackage p\n"))
				if err != nil {
					t.Fatal(err)
				}
				return tags
			}
			info := fileInfo{goos: tc.goos, goarch: tc.goarch, tags: parseTags(tc.expr)}
			var cgo *cgoTagsAndOpts
			if tc.cgoExpr != "" {
				cgo = &cgoTagsAndOpts{buildTags: parseTags(tc.cgoExpr)}
			}
			var sb platformStringsBuilder
			getPlatformStringsAddFunction(c, info, cgo)(&sb, "dep")
			want := rule.PlatformStrings{}
			if tc.generic {
				want.Generic = []string{"dep"}
			}
			if len(tc.os) > 0 {
				want.OS = make(map[string][]string)
				for _, os := range tc.os {
					want.OS[prefix+os] = []string{"dep"}
				}
			}
			if len(tc.arch) > 0 {
				want.Arch = make(map[string][]string)
				for _, arch := range tc.arch {
					want.Arch[prefix+arch] = []string{"dep"}
				}
			}
			if len(tc.pairs) > 0 {
				want.Platform = make(map[rule.PlatformConstraint][]string)
				for _, pair := range tc.pairs {
					os, arch, _ := strings.Cut(pair, "_")
					want.Platform[rule.PlatformConstraint{Platform: rule.Platform{OS: os, Arch: arch}, ConstraintPrefix: prefix}] = []string{"dep"}
				}
			}
			if diff := cmp.Diff(want, filterPlatforms(sb.build(), getGoConfig(c).platforms)); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}
		})
	}
}

func TestGoPlatformsMixedConstraints(t *testing.T) {
	c, _, _ := testConfig(t, "-go_platforms=linux_amd64,linux_arm64,darwin_arm64")
	var sb platformStringsBuilder
	for _, info := range []fileInfo{{goos: "linux"}, {goarch: "amd64"}, {goos: "darwin", goarch: "arm64"}} {
		getPlatformStringsAddFunction(c, info, nil)(&sb, "shared")
	}
	got := filterPlatforms(sb.build(), getGoConfig(c).platforms)
	if len(got.Platform) != 3 || len(got.OS) != 0 || len(got.Arch) != 0 {
		t.Fatalf("unexpected constraints: %#v", got)
	}
	for p := range got.Platform {
		if (p.OS != "linux" || (p.Arch != "amd64" && p.Arch != "arm64")) && (p.OS != "darwin" || p.Arch != "arm64") {
			t.Errorf("unsupported pair: %v", p)
		}
	}
	getPlatformStringsAddFunction(c, fileInfo{}, nil)(&sb, "shared")
	if diff := cmp.Diff(rule.PlatformStrings{Generic: []string{"shared"}}, filterPlatforms(sb.build(), getGoConfig(c).platforms)); diff != "" {
		t.Errorf("unconditional import should dominate: %s", diff)
	}
}
