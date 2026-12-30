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

package proto

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"github.com/bazel-contrib/bazel-gazelle/v2/merger"
	"github.com/bazel-contrib/bazel-gazelle/v2/resolve"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	"github.com/bazel-contrib/bazel-gazelle/v2/testtools"
	"github.com/bazel-contrib/bazel-gazelle/v2/walk"
	gazelleconfig "github.com/bazelbuild/bazel-gazelle/config"

	bzl "github.com/bazel-contrib/buildtools/v10/build"
)

func TestGenerateRules(t *testing.T) {
	if runtime.GOOS == "windows" {
		// TODO(jayconrod): set up testdata directory on windows before running test
		if _, err := os.Stat("testdata"); os.IsNotExist(err) {
			t.Skip("testdata missing on windows due to lack of symbolic links")
		} else if err != nil {
			t.Fatal(err)
		}
	}

	repoRoot, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	c, lang, cexts := testConfig(t, repoRoot)
	cache := walk.NewCache(c)
	err = walk.Walk(t.Context(), c, cexts, cache, []string{repoRoot}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		isTest := false
		for _, name := range args.RegularFiles {
			if name == "BUILD.want" {
				isTest = true
				break
			}
		}
		if !isTest {
			return walk.WalkFuncResult{}, nil
		}
		t.Run(args.Rel, func(t *testing.T) {
			res, err := lang.Generate(t.Context(), language.GenerateArgs{
				Config:       args.Config,
				Dir:          args.Dir,
				Rel:          args.Rel,
				File:         args.File,
				Subdirs:      args.Subdirs,
				RegularFiles: args.RegularFiles,
				GenFiles:     args.GenFiles,
				Cache:        cache,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Empty) > 0 {
				t.Errorf("got %d empty rules; want 0", len(res.Empty))
			}
			f := rule.EmptyFile("test", "")
			for _, r := range res.Gen {
				r.Insert(f)
			}
			convertImportsAttrs(f)
			merger.NewLoadFixer(protoLibraryLoadInfo()).Fix(f)
			f.Sync()
			got := string(bzl.Format(f.File))
			wantPath := filepath.Join(args.Dir, "BUILD.want")
			wantBytes, err := os.ReadFile(wantPath)
			if err != nil {
				t.Fatalf("error reading %s: %v", wantPath, err)
			}
			want := string(wantBytes)

			if got != want {
				t.Errorf("GenerateRules %q: got:\n%s\nwant:\n%s", args.Rel, got, want)
			}
		})
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGenerateRulesEmpty(t *testing.T) {
	lang := NewV2()
	c := config.New()
	c.Exts[protoName] = &ProtoConfig{}

	oldContent := []byte(`
proto_library(
    name = "dead_proto",
    srcs = ["foo.proto"],
)

proto_library(
    name = "live_proto",
    srcs = ["bar.proto"],
)

COMPLICATED_SRCS = ["baz.proto"]

proto_library(
    name = "complicated_proto",
    srcs = COMPLICATED_SRCS,
)
`)
	old, err := rule.LoadData("BUILD.bazel", "", oldContent)
	if err != nil {
		t.Fatal(err)
	}
	genFiles := []string{"bar.proto"}
	res, err := lang.(language.Generator).Generate(t.Context(), language.GenerateArgs{
		Config:   c,
		Rel:      "foo",
		File:     old,
		GenFiles: genFiles,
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
	want := `proto_library(name = "dead_proto")`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestGeneratePackage(t *testing.T) {
	if runtime.GOOS == "windows" {
		// TODO(jayconrod): set up testdata directory on windows before running test
		if _, err := os.Stat("testdata"); os.IsNotExist(err) {
			t.Skip("testdata missing on windows due to lack of symbolic links")
		} else if err != nil {
			t.Fatal(err)
		}
	}

	lang := NewV2()
	c, _, _ := testConfig(t, "testdata")
	dir := filepath.FromSlash("testdata/protos")
	res, err := lang.(language.Generator).Generate(t.Context(), language.GenerateArgs{
		Config:       c,
		Dir:          dir,
		Rel:          "protos",
		RegularFiles: []string{"foo.proto"},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := res.Gen[0]
	got := r.PrivateAttr(PackageKey).(Package)
	want := Package{
		Name: "bar.foo",
		Files: map[string]FileInfo{
			"foo.proto": {
				Path:        filepath.Join(dir, "foo.proto"),
				Name:        "foo.proto",
				PackageName: "bar.foo",
				Options:     []Option{{Key: "go_package", Value: "example.com/repo/protos"}},
				Imports: []string{
					"google/protobuf/any.proto",
					"protos/sub/sub.proto",
				},
				HasServices: true,
				Services:    []string{"Quux"},
			},
		},
		Imports: map[string]bool{
			"google/protobuf/any.proto": true,
			"protos/sub/sub.proto":      true,
		},
		Options: map[string]string{
			"go_package": "example.com/repo/protos",
		},
		HasServices: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v; want %#v", got, want)
	}
}

func TestFileModeImports(t *testing.T) {
	if runtime.GOOS == "windows" {
		// TODO(jayconrod): set up testdata directory on windows before running test
		if _, err := os.Stat("testdata"); os.IsNotExist(err) {
			t.Skip("testdata missing on windows due to lack of symbolic links")
		} else if err != nil {
			t.Fatal(err)
		}
	}

	lang := NewV2()
	c, _, _ := testConfig(t, "testdata")
	c.Exts[protoName] = &ProtoConfig{
		Mode: FileMode,
	}

	dir := filepath.FromSlash("testdata/file_mode")
	res, err := lang.(language.Generator).Generate(t.Context(), language.GenerateArgs{
		Config:       c,
		Dir:          dir,
		Rel:          "file_mode",
		RegularFiles: []string{"foo.proto", "bar.proto"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Gen) != 2 {
		t.Error("expected 2 generated packages")
	}

	bar := res.Gen[0].PrivateAttr(PackageKey).(Package)
	foo := res.Gen[1].PrivateAttr(PackageKey).(Package)

	// I believe the packages are sorted by name, but just in case..
	if bar.RuleName == "foo" {
		bar, foo = foo, bar
	}

	expectedFoo := Package{
		Name:     "file_mode",
		RuleName: "foo",
		Files: map[string]FileInfo{
			"foo.proto": {
				Path:        filepath.Join(dir, "foo.proto"),
				Name:        "foo.proto",
				PackageName: "file_mode",
				Messages:    []string{"Foo"},
			},
		},
		Imports: map[string]bool{},
		Options: map[string]string{},
	}

	expectedBar := Package{
		Name:     "file_mode",
		RuleName: "bar",
		Files: map[string]FileInfo{
			"bar.proto": {
				Path:        filepath.Join(dir, "bar.proto"),
				Name:        "bar.proto",
				PackageName: "file_mode",
				Imports: []string{
					"file_mode/foo.proto",
				},
				Messages: []string{"Bar"},
			},
		},
		// Imports should contain foo.proto. This is specific to file mode.
		// In package mode, this import would be omitted as both foo.proto
		// and bar.proto exist within the same package.
		Imports: map[string]bool{
			"file_mode/foo.proto": true,
		},
		Options: map[string]string{},
	}

	if !reflect.DeepEqual(foo, expectedFoo) {
		t.Errorf("got %#v; want %#v", foo, expectedFoo)
	}
	if !reflect.DeepEqual(bar, expectedBar) {
		t.Errorf("got %#v; want %#v", bar, expectedBar)
	}
}

func TestFileModeDottedNames(t *testing.T) {
	for _, tt := range []struct {
		name   string
		files  []string
		old    string
		mapped string   // kind replaced by map_kind
		want   []string // rule names in the order of files
	}{
		{
			name:  "new rules",
			files: []string{"order.v1.proto", "user.v1.proto"},
			want:  []string{"order_v1_proto", "user_v1_proto"},
		}, {
			name:  "unique names",
			files: []string{"user.v1.proto", "audit.user_v1.proto"},
			want:  []string{"v1_proto", "user_v1_proto"},
		}, {
			name:  "file added to new rules",
			files: []string{"item.v1.proto", "order.v1.proto", "user.v1.proto"},
			old: `proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])
proto_library(name = "user_v1_proto", srcs = ["user.v1.proto"])`,
			want: []string{"v1_proto", "order_v1_proto", "user_v1_proto"},
		}, {
			name:  "added file has a rule",
			files: []string{"item.v1.proto", "order.v1.proto", "user.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])
my_proto_library(name = "user_v1_proto", srcs = ["user.v1.proto"])`,
			want: []string{"v1_proto", "order_v1_proto", "user_v1_proto"},
		}, {
			name:  "long name is used by another file",
			files: []string{"item.v1.proto", "order.v1.proto", "order-v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto", "order_v1_proto"},
		}, {
			name:  "long name is another kind",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
filegroup(name = "order_v1_proto", srcs = ["order.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "hand-written prefixes",
			files: []string{"item.v1.proto", "order.v1.proto", "user.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"], import_prefix = "legacy")
proto_library(name = "user_v1_proto", srcs = ["user.v1.proto"], strip_import_prefix = "")`,
			want: []string{"v1_proto", "v1_proto", "v1_proto"},
		}, {
			name:  "short name is kept",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `# keep
proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "srcs are kept",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `proto_library(
    name = "v1_proto",
    srcs = ["item.v1.proto"],  # keep
)
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "source is kept",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `proto_library(
    name = "v1_proto",
    srcs = [
        "item.v1.proto",  # keep
    ],
)
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "Go rule is kept",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])
go_proto_library(
    name = "orders_go_proto",
    protos = [":order_v1_proto"],  # keep
)`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "variable in srcs",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto", EXTRA])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "Go rules of existing rules",
			files: []string{"item.v1.proto", "order.v1.proto", "user.v1.proto", "pay.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])
proto_library(name = "user_v1_proto", srcs = ["user.v1.proto"])
proto_library(name = "pay_v1_proto", srcs = ["pay.v1.proto"])
go_proto_library(name = "order_v1_go_proto", proto = ":order_v1_proto")
go_proto_library(name = "user_v1_go_proto", protos = [":user_v1_proto"])
go_proto_library(name = "pay_v1_go_proto", protos = [":v1_proto"])`,
			want: []string{"v1_proto", "order_v1_proto", "user_v1_proto", "v1_proto"},
		}, {
			name:  "Go rule of short name has another file",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])
go_proto_library(name = "v1_go_proto", proto = ":order_v1_proto")`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "short name has two files",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto", "order.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "file has both rules",
			files: []string{"order.v1.proto", "user.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["order.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["order.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "long name is used by rule with other file",
			files: []string{"item.v1.proto", "order.v1.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["item.v1.proto"])
proto_library(name = "order_v1_proto", srcs = ["old.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "file in rule with other name",
			files: []string{"order.v1.proto", "user.v1.proto"},
			old:   `proto_library(name = "users_proto", srcs = ["user.v1.proto"])`,
			want:  []string{"v1_proto", "users_proto"},
		}, {
			name:  "name from package",
			files: []string{"metrics._.proto", "service.root.proto"},
			want:  []string{"service_root_proto", "root_proto"},
		}, {
			name:  "long name is short name",
			files: []string{"v1.proto", "order.v1.proto"},
			want:  []string{"v1_proto", "order_v1_proto"},
		}, {
			name:  "short name exists",
			files: []string{"order.v1.proto", "user.v1.proto"},
			old:   `filegroup(name = "v1_proto")`,
			want:  []string{"v1_proto", "v1_proto"},
		}, {
			name:  "long name exists",
			files: []string{"order.v1.proto", "user.v1.proto"},
			old:   `filegroup(name = "user_v1_proto")`,
			want:  []string{"order_v1_proto", "v1_proto"},
		}, {
			name:  "long name is short name of another file",
			files: []string{"order.v1.proto", "user.v1.proto", "audit.user_v1.proto"},
			want:  []string{"order_v1_proto", "v1_proto", "user_v1_proto"},
		}, {
			name:  "Go rule name exists",
			files: []string{"order.v1.proto", "user.v1.proto"},
			old:   `go_proto_library(name = "user_v1_go_proto")`,
			want:  []string{"order_v1_proto", "v1_proto"},
		}, {
			name:  "Go rule name of another file",
			files: []string{"order.v1.proto", "user.v1.proto", "user_v1_go.proto"},
			want:  []string{"order_v1_proto", "v1_proto", "user_v1_go_proto"},
		}, {
			name:  "file listed by two rules",
			files: []string{"order.v1.proto", "user.v1.proto"},
			old: `proto_library(name = "users_proto", srcs = ["user.v1.proto"])
proto_library(name = "users_legacy_proto", srcs = ["user.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto"},
		}, {
			name:  "matched rule used by another file",
			files: []string{"order.v1.proto", "user.v1.proto", "audit.users.proto"},
			old: `proto_library(name = "v1_proto", srcs = ["order.v1.proto"])
proto_library(name = "users_proto", srcs = ["user.v1.proto"])`,
			want: []string{"v1_proto", "v1_proto", "users_proto"},
		}, {
			name:   "mapped kind",
			files:  []string{"order.v1.proto", "user.v1.proto"},
			mapped: "proto_library",
			want:   []string{"v1_proto", "v1_proto"},
		}, {
			name:   "existing rules with mapped kind",
			files:  []string{"item.v1.proto", "order.v1.proto", "user.v1.proto"},
			mapped: "old_proto",
			old:    `old_proto(name = "users_proto", srcs = ["user.v1.proto"])`,
			want:   []string{"item_v1_proto", "order_v1_proto", "v1_proto"},
		}, {
			name:   "wrapper of mapped kind",
			files:  []string{"order.v1.proto", "user.v1.proto"},
			mapped: "old_proto",
			old:    `old_wrapper(name = "users_proto", srcs = ["user.v1.proto"])`,
			want:   []string{"v1_proto", "v1_proto"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("package demo.service_root;"), 0o666); err != nil {
					t.Fatal(err)
				}
			}
			f, err := rule.LoadData(filepath.Join(dir, "BUILD.bazel"), "", []byte(tt.old))
			if err != nil {
				t.Fatal(err)
			}
			c := config.New()
			c.Exts[protoName] = &ProtoConfig{Mode: FileMode}
			c.AliasMap = map[string]string{"my_proto_library": "proto_library", "old_wrapper": "old_proto"}
			c.KindMap = map[string]config.MappedKind{"proto_library": {KindName: "proto_library"}}
			if tt.mapped != "" {
				c.KindMap[tt.mapped] = config.MappedKind{KindName: "other_proto"}
			}
			res, err := NewV2().(language.Generator).Generate(t.Context(), language.GenerateArgs{
				Config:       c,
				Dir:          dir,
				File:         f,
				RegularFiles: tt.files,
			})
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, len(tt.files))
			for _, r := range res.Gen {
				got[slices.Index(tt.files, r.AttrStrings("srcs")[0])] = r.Name()
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v; want %v", got, tt.want)
			}
		})
	}
}

// TestConsumedGenFiles checks that generated files that have been consumed by
// other rules should not be added to the rule
func TestConsumedGenFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		// TODO(jayconrod): set up testdata directory on windows before running test
		if _, err := os.Stat("testdata"); os.IsNotExist(err) {
			t.Skip("testdata missing on windows due to lack of symbolic links")
		} else if err != nil {
			t.Fatal(err)
		}
	}

	oldContent := []byte(`
proto_library(
    name = "existing_gen_proto",
    srcs = ["gen.proto"],
)
proto_library(
    name = "dead_proto",
    srcs = ["dead.proto"],
)
`)
	old, err := rule.LoadData("BUILD.bazel", "", oldContent)
	if err != nil {
		t.Fatal(err)
	}

	genRule1 := rule.NewRule("proto_library", "gen_proto")
	genRule1.SetAttr("srcs", []string{"gen.proto"})
	genRule2 := rule.NewRule("filegroup", "filegroup_protos")
	genRule2.SetAttr("srcs", []string{"gen.proto", "gen_not_consumed.proto"})

	c, lang, _ := testConfig(t, "testdata")

	res, err := lang.(language.Generator).Generate(t.Context(), language.GenerateArgs{
		Config:       c,
		Dir:          filepath.FromSlash("testdata/protos"),
		File:         old,
		Rel:          "protos",
		RegularFiles: []string{"foo.proto"},
		GenFiles:     []string{"gen.proto", "gen_not_consumed.proto"},
		OtherGen:     []*rule.Rule{genRule1, genRule2},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Make sure that "gen.proto" is not added to existing foo_proto rule
	// because it is consumed by existing_gen_proto proto_library.
	// "gen_not_consumed.proto" is added to existing foo_proto rule because
	// it is not consumed by "proto_library". "filegroup" consumption is
	// ignored.
	fg := rule.EmptyFile("test_gen", "")
	for _, r := range res.Gen {
		r.Insert(fg)
	}
	gotGen := strings.TrimSpace(string(fg.Format()))
	wantGen := `proto_library(
    name = "protos_proto",
    srcs = [
        "foo.proto",
        "gen_not_consumed.proto",
    ],
    visibility = ["//visibility:public"],
)`

	if gotGen != wantGen {
		t.Errorf("got:\n%s\nwant:\n%s", gotGen, wantGen)
	}

	// Make sure that gen.proto is not among empty because it is in GenFiles
	fe := rule.EmptyFile("test_empty", "")
	for _, r := range res.Empty {
		r.Insert(fe)
	}
	got := strings.TrimSpace(string(fe.Format()))
	want := `proto_library(name = "dead_proto")`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRuleName(t *testing.T) {
	testCases := []struct {
		name     string
		input    []string
		expected string
	}{
		{
			name:     "simple valid name",
			input:    []string{"foo"},
			expected: "foo_proto",
		},
		{
			name:     "hyphen replaced",
			input:    []string{"foo-bar"},
			expected: "foo_bar_proto",
		},
		{
			name:     "slash and dollar replaced",
			input:    []string{"foo/bar$baz"},
			expected: "bar_baz_proto",
		},
		{
			name:     "only illegal characters",
			input:    []string{"-!@#$%^&*()"},
			expected: "root_proto",
		},
		{
			name:     "underscore and digits preserved",
			input:    []string{"abc_123"},
			expected: "abc_123_proto",
		},
		{
			name:     "non-ASCII characters stripped",
			input:    []string{"测试-example"},
			expected: "example_proto",
		},
		{
			name:     "unicode characters removed",
			input:    []string{"foo🔥bar"},
			expected: "foo_bar_proto",
		},
		{
			name:     "illegal leading characters",
			input:    []string{"!!bad#name$"},
			expected: "bad_name_proto",
		},
		{
			name:     "multiple inputs, first valid used",
			input:    []string{"!!!", "valid_name"},
			expected: "valid_name_proto",
		},
		{
			name:     "empty input",
			input:    []string{},
			expected: "root_proto",
		},
		{
			name:     "package name",
			input:    []string{"foo.bar"},
			expected: "bar_proto",
		},
		{
			name:     "explicit package name",
			input:    []string{"example.com/protos/foo;package_name"},
			expected: "package_name_proto",
		},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			result := RuleName(tt.input...)
			if result != tt.expected {
				t.Errorf("RuleName(%v) = %q; want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func testConfig(t *testing.T, repoRoot string) (*config.Config, language.Generator, []config.Configurer) {
	cexts := []config.Configurer{
		&config.CommonConfigurer{},
		&walk.Configurer{},
		&resolve.Configurer{},
	}
	lang := NewV2().(language.Generator)
	c := testtools.NewTestConfig(t, cexts, []language.Language{NewV2()}, []string{
		"-build_file_name=BUILD.old",
		"-repo_root=" + repoRoot,
	})
	cexts = append(cexts, compat.MustConfigurerV2(NewV2()))
	// Call "Configure" in the root directory so that extensions have a chance
	// to initialize.
	for _, cext := range cexts {
		if _, ok := cext.(*resolve.Configurer); ok {
			if err := compat.MustConfigurerV2(cext).Configure(t.Context(), config.ConfigureArgs{Config: c, Rel: "", File: nil}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return c, lang, cexts
}

func protoLibraryLoadInfo() []rule.LoadInfo {
	loadFrom := protoLibraryKind.LoadedFrom
	loadFrom.Repo = protobufWorkspaceName
	return []rule.LoadInfo{{
		Name:    loadFrom.String(),
		Symbols: []string{"proto_library"},
	}}
}

// convertImportsAttrs copies private attributes to regular attributes, which
// will later be written out to build files. This allows tests to check the
// values of private attributes with simple string comparison.
func convertImportsAttrs(f *rule.File) {
	for _, r := range f.Rules {
		v := r.PrivateAttr(gazelleconfig.GazelleImportsKey)
		if v != nil {
			r.SetAttr(gazelleconfig.GazelleImportsKey, v)
		}
	}
}
