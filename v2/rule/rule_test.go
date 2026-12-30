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

package rule

import (
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	bzl "github.com/bazel-contrib/buildtools/v10/build"
)

// This file contains tests for File, Load, Rule, and related functions.
// Tests only cover some basic functionality and a few non-obvious cases.
// Most test coverage will come from clients of this package.

func TestEditAndSync(t *testing.T) {
	old := []byte(`
load("a.bzl", "x_library")

x_library(name = "foo")

load("b.bzl", y_library = "y")

y_library(name = "bar")
`)
	f, err := LoadData(filepath.Join("old", "BUILD.bazel"), "", old)
	if err != nil {
		t.Fatal(err)
	}

	loadA := f.Loads[0]
	loadA.Delete()
	loadB := f.Loads[1]
	loadB.Add("x_library")
	loadB.Remove("y_library")
	loadC := NewLoad("c.bzl")
	loadC.AddAlias("z_library", "z")
	loadC.Add("y_library")
	loadC.Insert(f, 3)

	foo := f.Rules[0]
	foo.Delete()
	bar := f.Rules[1]
	bar.SetAttr("srcs", []string{"bar.y"})
	loadMaybe := NewLoad("//some:maybe.bzl")
	loadMaybe.Add("maybe")
	loadMaybe.Insert(f, 0)
	baz := NewRule("maybe", "baz")
	baz.AddArg(&bzl.LiteralExpr{Token: "z"})
	baz.AddArg(&bzl.LiteralExpr{Token: "z"})
	if err := baz.UpdateArg(0, &bzl.LiteralExpr{Token: "z0"}); err != nil {
		t.Fatal(err)
	}
	if err := baz.UpdateArg(10, &bzl.LiteralExpr{Token: "blah"}); err == nil {
		t.Fatalf("want error because tried to modify an arg outside of arg bounds, got nil")
	}
	baz.SetAttr("srcs", GlobValue{
		Patterns: []string{"**"},
		Excludes: []string{"*.pem"},
	})
	baz.Insert(f)

	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
load("//some:maybe.bzl", "maybe")
load("b.bzl", "x_library")
load(
    "c.bzl",
    "y_library",
    z = "z_library",
)

y_library(
    name = "bar",
    srcs = ["bar.y"],
)

maybe(
    z0,
    z,
    name = "baz",
    srcs = glob(
        ["**"],
        exclude = ["*.pem"],
    ),
)
`)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPassInserted(t *testing.T) {
	old := []byte(`
load("a.bzl", "baz")

def foo():
    go_repository(name = "bar")
`)
	f, err := LoadMacroData(filepath.Join("old", "repo.bzl"), "", "foo", old)
	if err != nil {
		t.Fatal(err)
	}

	f.Rules[0].Delete()
	f.Sync()
	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
load("a.bzl", "baz")

def foo():
    pass
`)

	if got != want {
		t.Errorf("got:\n%s\nwant:%s", got, want)
	}
}

func TestPassRemoved(t *testing.T) {
	old := []byte(`
load("a.bzl", "baz")

def foo():
    pass
`)
	f, err := LoadMacroData(filepath.Join("old", "repo.bzl"), "", "foo", old)
	if err != nil {
		t.Fatal(err)
	}

	bar := NewRule("go_repository", "bar")
	bar.Insert(f)
	f.Sync()
	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
load("a.bzl", "baz")

def foo():
    go_repository(name = "bar")
`)

	if got != want {
		t.Errorf("got:\n%s\nwant:%s", got, want)
	}
}

func TestFunctionInserted(t *testing.T) {
	f, err := LoadMacroData(filepath.Join("old", "repo.bzl"), "", "foo", nil)
	if err != nil {
		t.Fatal(err)
	}

	bar := NewRule("go_repository", "bar")
	bar.Insert(f)
	f.Sync()
	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
def foo():
    go_repository(name = "bar")
`)

	if got != want {
		t.Errorf("got:\n%s\nwant:%s", got, want)
	}
}

func TestArgsAlwaysEndUpBeforeKwargs(t *testing.T) {
	f, err := LoadData(filepath.Join("old", "BUILD.bazel"), "", nil)
	if err != nil {
		t.Fatal(err)
	}

	bar := NewRule("maybe", "bar")
	bar.SetAttr("url", "https://doesnotexist.com")
	bar.AddArg(&bzl.Ident{Name: "http_archive"})
	bar.Insert(f)
	f.Sync()
	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
maybe(
    http_archive,
    name = "bar",
    url = "https://doesnotexist.com",
)
`)

	if got != want {
		t.Errorf("got:\n%s\nwant:%s", got, want)
	}
}

func TestDeleteSyncDelete(t *testing.T) {
	old := []byte(`
x_library(name = "foo")

# comment

x_library(name = "bar")
`)
	f, err := LoadData(filepath.Join("old", "BUILD.bazel"), "", old)
	if err != nil {
		t.Fatal(err)
	}

	foo := f.Rules[0]
	bar := f.Rules[1]
	foo.Delete()
	f.Sync()
	bar.Delete()
	f.Sync()
	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`# comment`)
	if got != want {
		t.Errorf("got:\n%s\nwant:%s", got, want)
	}
}

func TestDeletePreservesDirectives(t *testing.T) {
	for _, tc := range []struct {
		desc, old, want string
		isMacro         bool
		del             func(f *File)
		wantDirectives  []Directive
	}{
		{
			desc: "directive above deleted load",
			old: `
# gazelle:exclude generated
load("//tools:defs.bzl", "unused_macro")
load("//tools:other.bzl", "used_macro")

used_macro(name = "x")
`,
			del: func(f *File) { f.Loads[0].Delete() },
			want: `
# gazelle:exclude generated

load("//tools:other.bzl", "used_macro")

used_macro(name = "x")
`,
			wantDirectives: []Directive{{"exclude", "generated"}},
		}, {
			desc: "other comments of a deleted rule are dropped",
			old: `
# Library for foo.
# gazelle:resolve go example.com/foo //foo
x_library(name = "foo")

x_library(name = "bar")
`,
			del: func(f *File) { f.Rules[0].Delete() },
			want: `
# gazelle:resolve go example.com/foo //foo

x_library(name = "bar")
`,
			wantDirectives: []Directive{{"resolve", "go example.com/foo //foo"}},
		}, {
			desc: "directive after deleted last statement",
			old: `
x_library(name = "foo")
# gazelle:exclude generated
`,
			del:            func(f *File) { f.Rules[0].Delete() },
			want:           `# gazelle:exclude generated`,
			wantDirectives: []Directive{{"exclude", "generated"}},
		}, {
			desc:    "directive above deleted rule in macro",
			isMacro: true,
			old: `
def deps():
    # gazelle:repository go_repository name=org_golang_x_net importpath=golang.org/x/net
    go_repository(name = "foo")
    go_repository(name = "bar")
`,
			del: func(f *File) { f.Rules[0].Delete() },
			want: `
def deps():
    # gazelle:repository go_repository name=org_golang_x_net importpath=golang.org/x/net

    go_repository(name = "bar")
`,
			wantDirectives: []Directive{{"repository", "go_repository name=org_golang_x_net importpath=golang.org/x/net"}},
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			load := func(data []byte) (*File, error) {
				if tc.isMacro {
					return LoadMacroData(filepath.Join("old", "deps.bzl"), "", "deps", data)
				}
				return LoadData(filepath.Join("old", "BUILD.bazel"), "", data)
			}
			f, err := load([]byte(tc.old))
			if err != nil {
				t.Fatal(err)
			}
			tc.del(f)
			got := f.Format()
			if want := strings.TrimSpace(tc.want); strings.TrimSpace(string(got)) != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
			reloaded, err := load(got)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(reloaded.Directives, tc.wantDirectives) {
				t.Errorf("directives after save: got %v, want %v", reloaded.Directives, tc.wantDirectives)
			}
		})
	}
}

func TestInsertDeleteSync(t *testing.T) {
	old := []byte("")
	f, err := LoadData(filepath.Join("old", "BUILD.bazel"), "", old)
	if err != nil {
		t.Fatal(err)
	}

	foo := NewRule("filegroup", "test")
	foo.Insert(f)
	foo.Delete()
	f.Sync()
	got := strings.TrimSpace(string(f.Format()))
	want := ""
	if got != want {
		t.Errorf("got:\n%s\nwant:%s", got, want)
	}
}

func TestSymbolsReturnsKeys(t *testing.T) {
	f, err := LoadData(filepath.Join("load", "BUILD.bazel"), "", []byte(`load("a.bzl", "y", z = "a")`))
	if err != nil {
		t.Fatal(err)
	}
	got := f.Loads[0].Symbols()
	want := []string{"y", "z"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v; want %#v", got, want)
	}
}

func TestLoadCommentsAreRetained(t *testing.T) {
	f, err := LoadData(filepath.Join("load", "BUILD.bazel"), "", []byte(`
load(
    "a.bzl",
    # Comment for a symbol that will be deleted.
    "baz",
    # Some comment without remapping.
    "foo",
    # Some comment with remapping.
    my_bar = "bar",
)
`))
	if err != nil {
		t.Fatal(err)
	}
	l := f.Loads[0]
	l.Remove("baz")
	f.Sync()
	l.Add("new_baz")
	f.Sync()

	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
load(
    "a.bzl",
    # Some comment without remapping.
    "foo",
    "new_baz",
    # Some comment with remapping.
    my_bar = "bar",
)
`)

	if got != want {
		t.Errorf("got:\n%s\nwant:%s", got, want)
	}
}

func TestKeepRule(t *testing.T) {
	for _, tc := range []struct {
		desc, src string
		want      bool
	}{
		{
			desc: "prefix",
			src: `
# keep
x_library(name = "x")
`,
			want: true,
		}, {
			desc: "prefix with description",
			src: `
# keep: hack, see more in ticket #42
x_library(name = "x")
`,
			want: true,
		}, {
			desc: "compact_suffix",
			src: `
x_library(name = "x") # keep
`,
			want: true,
		}, {
			desc: "multiline_internal",
			src: `
x_library( # keep
    name = "x",
)
`,
			want: false,
		}, {
			desc: "multiline_suffix",
			src: `
x_library(
    name = "x",
) # keep
`,
			want: true,
		}, {
			desc: "after",
			src: `
x_library(name = "x")
# keep
`,
			want: false,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			f, err := LoadData(filepath.Join(tc.desc, "BUILD.bazel"), "", []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Rules[0].ShouldKeep(); got != tc.want {
				t.Errorf("got %v; want %v", got, tc.want)
			}
		})
	}
}

func TestShouldKeepExpr(t *testing.T) {
	for _, tc := range []struct {
		desc, src string
		path      func(e bzl.Expr) bzl.Expr
		want      bool
	}{
		{
			desc: "before",
			src: `
# keep
"s"
`,
			want: true,
		}, {
			desc: "before with description",
			src: `
# keep: we need it for the ninja feature
"s"
`,
			want: true,
		}, {
			desc: "before but not the correct prefix (keeping)",
			src: `
			# keeping this for now
"s"
`,
			want: false,
		}, {
			desc: "before but not the correct prefix (no colon)",
			src: `
			# keep this around for the time being
"s"
`,
			want: false,
		}, {
			desc: "suffix",
			src: `
"s" # keep
`,
			want: true,
		}, {
			desc: "after",
			src: `
"s"
# keep
`,
			want: false,
		}, {
			desc: "list_elem_prefix",
			src: `
[
    # keep
    "s",
]
`,
			path: func(e bzl.Expr) bzl.Expr { return e.(*bzl.ListExpr).List[0] },
			want: true,
		}, {
			desc: "list_elem_suffix",
			src: `
[
    "s", # keep
]
`,
			path: func(e bzl.Expr) bzl.Expr { return e.(*bzl.ListExpr).List[0] },
			want: true,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			ast, err := bzl.Parse(tc.desc, []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			expr := ast.Stmt[0]
			if tc.path != nil {
				expr = tc.path(expr)
			}
			got := ShouldKeep(expr)
			if got != tc.want {
				t.Errorf("got %v; want %v", got, tc.want)
			}
		})
	}
}

func TestInternalVisibility(t *testing.T) {
	tests := []struct {
		rel      string
		expected string
	}{
		{rel: "internal", expected: "//:__subpackages__"},
		{rel: "a/b/internal", expected: "//a/b:__subpackages__"},
		{rel: "a/b/internal/c", expected: "//a/b:__subpackages__"},
		{rel: "a/b/internal/c/d", expected: "//a/b:__subpackages__"},
		{rel: "a/b/internal/c/internal", expected: "//a/b/internal/c:__subpackages__"},
		{rel: "a/b/internal/c/internal/d", expected: "//a/b/internal/c:__subpackages__"},
	}

	for _, tt := range tests {
		if actual := CheckInternalVisibility(tt.rel, "default"); actual != tt.expected {
			t.Errorf("got %v; want %v", actual, tt.expected)
		}
	}
}

func TestSortLoadsByName(t *testing.T) {
	f, err := LoadMacroData(
		filepath.Join("third_party", "repos.bzl"),
		"", "repos",
		[]byte(`load("@bazel_gazelle//:deps.bzl", "go_repository")
load("//some:maybe.bzl", "maybe")
load("//some2:maybe.bzl", "maybe2")
load("//some1:maybe4.bzl", "maybe1")
load("b.bzl", "x_library")
def repos():
    go_repository(
        name = "com_github_bazelbuild_bazel_gazelle",
    )
`))
	if err != nil {
		t.Error(err)
	}
	sort.Stable(loadsByName{
		loads: f.Loads,
		exprs: f.File.Stmt,
	})
	f.Sync()

	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
load("@bazel_gazelle//:deps.bzl", "go_repository")
load("//some:maybe.bzl", "maybe")
load("//some1:maybe4.bzl", "maybe1")
load("//some2:maybe.bzl", "maybe2")
load("b.bzl", "x_library")

def repos():
    go_repository(
        name = "com_github_bazelbuild_bazel_gazelle",
    )
`)

	if got != want {
		t.Errorf("got:\n%s\nwant:%s", got, want)
	}
}

func TestSortRulesByKindAndName(t *testing.T) {
	f, err := LoadMacroData(
		filepath.Join("third_party", "repos.bzl"),
		"", "repos",
		[]byte(`load("@bazel_gazelle//:deps.bzl", "go_repository")
def repos():
    some_other_call_rule()
    go_repository(
        name = "com_github_andybalholm_cascadia",
    )
    go_repository(
        name = "com_github_bazelbuild_buildtools",
    )
    go_repository(
        name = "com_github_bazelbuild_rules_go",
    )
    go_repository(
        name = "com_github_bazelbuild_bazel_gazelle",
    )
    a_rule(
        name = "name1",
    )
`))
	if err != nil {
		t.Error(err)
	}
	sort.Stable(rulesByKindAndName{
		rules: f.Rules,
		exprs: f.function.stmt.Body,
	})
	repos := []string{
		"name1",
		"com_github_andybalholm_cascadia",
		"com_github_bazelbuild_bazel_gazelle",
		"com_github_bazelbuild_buildtools",
		"com_github_bazelbuild_rules_go",
	}
	for i, r := range repos {
		rule := f.Rules[i]
		if rule.Name() != r {
			t.Errorf("expect rule %s at %d, got %s", r, i, rule.Name())
		}
		if rule.Index() != i {
			t.Errorf("expect rule %s with index %d, got %d", r, i, rule.Index())
		}
		if f.function.stmt.Body[i] != rule.expr {
			t.Errorf("underlying syntax tree of rule %s not sorted", r)
		}
	}

	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
load("@bazel_gazelle//:deps.bzl", "go_repository")

def repos():
    a_rule(
        name = "name1",
    )
    go_repository(
        name = "com_github_andybalholm_cascadia",
    )

    go_repository(
        name = "com_github_bazelbuild_bazel_gazelle",
    )
    go_repository(
        name = "com_github_bazelbuild_buildtools",
    )
    go_repository(
        name = "com_github_bazelbuild_rules_go",
    )
    some_other_call_rule()
`)

	if got != want {
		t.Errorf("got:%s\nwant:%s", got, want)
	}
}

func TestCheckFile(t *testing.T) {
	f := File{Rules: []*Rule{
		NewRule("go_repository", "com_google_cloud_go_pubsub"),
		NewRule("go_repository", "com_google_cloud_go_pubsub"),
	}}
	err := checkFile(&f)
	if err == nil {
		t.Errorf("muliple rules with the same name should not be tolerated")
	}

	f = File{Rules: []*Rule{
		NewRule("go_rules_dependencies", ""),
		NewRule("go_register_toolchains", ""),
	}}
	err = checkFile(&f)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestAttributeComment(t *testing.T) {
	f, err := LoadData(filepath.Join("old", "BUILD.bazel"), "", nil)
	if err != nil {
		t.Fatal(err)
	}

	r := NewRule("a_rule", "name1")
	r.SetAttr("deps", []string{"foo", "bar", "baz"})
	r.SetAttr("hdrs", []string{"foo", "bar", "baz"})
	hdrComments := r.AttrComments("hdrs")
	hdrComments.Before = append(hdrComments.Before, bzl.Comment{
		Token: "# do not sort",
	})

	r.Insert(f)

	got := strings.TrimSpace(string(f.Format()))
	want := strings.TrimSpace(`
a_rule(
    name = "name1",
    # do not sort
    hdrs = [
        "foo",
        "bar",
        "baz",
    ],
    deps = [
        "bar",
        "baz",
        "foo",
    ],
)
`)

	if got != want {
		t.Errorf("got:%s\nwant:%s", got, want)
	}
}

func TestSimpleArgument(t *testing.T) {
	f := EmptyFile("foo", "bar")

	r := NewRule("export_files", "")
	r.AddArg(&bzl.CallExpr{
		X: &bzl.Ident{Name: "glob"},
		List: []bzl.Expr{
			&bzl.ListExpr{
				List: []bzl.Expr{
					&bzl.StringExpr{Value: "**"},
				},
			},
		},
	})

	r.Insert(f)
	f.Sync()

	got := strings.TrimSpace(string(bzl.FormatWithoutRewriting(f.File)))
	want := strings.TrimSpace(`
export_files(glob(["**"]))
`)

	if got != want {
		t.Errorf("got:%s\nwant:%s", got, want)
	}
}

func TestAttributeValueSorting(t *testing.T) {
	f := EmptyFile("foo", "bar")

	r := NewRule("a_rule", "")
	r.SetAttr("deps", []string{"foo", "bar", "baz"})
	r.SetAttr("srcs", UnsortedStrings{"foo", "bar", "baz"})
	r.SetAttr("hdrs", []string{"foo", "bar", "baz"})

	r.Insert(f)
	f.Sync()

	got := strings.TrimSpace(string(bzl.FormatWithoutRewriting(f.File)))
	want := strings.TrimSpace(`
a_rule(
    srcs = [
        "foo",
        "bar",
        "baz",
    ],
    hdrs = [
        "foo",
        "bar",
        "baz",
    ],
    deps = [
        "bar",
        "baz",
        "foo",
    ],
)
`)

	if got != want {
		t.Errorf("got:%s\nwant:%s", got, want)
	}
}

func TestAttributeValueSortingOverride(t *testing.T) {
	f := EmptyFile("foo", "bar")

	r := NewRule("a_rule", "")
	r.SetAttr("deps", []string{"foo", "bar", "baz"})
	r.SetAttr("srcs", UnsortedStrings{"foo", "bar", "baz"})
	r.SetAttr("hdrs", []string{"foo", "bar", "baz"})
	r.SetSortedAttrs([]string{"srcs", "hdrs"})

	r.Insert(f)
	f.Sync()

	got := strings.TrimSpace(string(bzl.FormatWithoutRewriting(f.File)))
	want := strings.TrimSpace(`
a_rule(
    srcs = [
        "foo",
        "bar",
        "baz",
    ],
    hdrs = [
        "bar",
        "baz",
        "foo",
    ],
    deps = [
        "foo",
        "bar",
        "baz",
    ],
)
`)

	if got != want {
		t.Errorf("got:%s\nwant:%s", got, want)
	}

	if !reflect.DeepEqual(r.SortedAttrs(), []string{"srcs", "hdrs"}) {
		t.Errorf("Unexpected r.SortedAttrs(): %v", r.SortedAttrs())
	}
}

func TestAttributeBool(t *testing.T) {
	for _, tc := range []struct {
		desc, src string
		want      bool
	}{
		{
			desc: "missing attribute returns false",
			src:  `my_rule(name = "my_name")`,
			want: false,
		}, {
			desc: "attribute is true",
			src:  `my_rule(name = "my_name", bool_attr = True)`,
			want: true,
		}, {
			desc: "attribute is false",
			src:  `my_rule(name = "my_name", bool_attr = False)`,
			want: false,
		}, {
			desc: "attribute is not a boolean literal returns false",
			src:  `my_rule(name = "my_name", bool_attr = "foo")`,
			want: false,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			f, err := LoadData("BUILD.bazel", "", []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Rules) != 1 {
				t.Fatalf("expected 1 rule, got %d", len(f.Rules))
			}
			r := f.Rules[0]
			got := r.AttrBool("bool_attr")
			if got != tc.want {
				t.Errorf("got %v; want %v", got, tc.want)
			}
		})
	}
}

func TestFileMutationTracking(t *testing.T) {
	for _, action := range []string{"attribute", "insert", "delete", "direct"} {
		t.Run(action, func(t *testing.T) {
			f, err := LoadData("BUILD.bazel", "", []byte("filegroup(name = \"target\")\n"))
			if err != nil {
				t.Fatal(err)
			}
			if f.IsModified() {
				t.Fatal("loaded file is modified")
			}
			switch action {
			case "attribute":
				f.Rules[0].SetAttr("srcs", []string{"new.txt"})
			case "insert":
				NewRule("filegroup", "new").Insert(f)
			case "delete":
				f.Rules[0].Delete()
			case "direct":
				f.MarkModified()
			}
			if !f.IsModified() {
				t.Fatal("mutation was not detected")
			}
			f.Sync()
			if !f.IsModified() {
				t.Fatal("Sync cleared mutation tracking")
			}
		})
	}
}

func TestScalarMergeStillNormalizesEscapedTokens(t *testing.T) {
	f, err := LoadData("BUILD.bazel", "", []byte(`custom(name = "target", value = "\x61")`))
	if err != nil {
		t.Fatal(err)
	}
	generated := NewRule("custom", "target")
	generated.SetAttr("value", "a")
	if err := MergeRules(generated, f.Rules[0], map[string]bool{"value": true}, f.Path); err != nil {
		t.Fatal(err)
	}
	if got := string(f.Format()); strings.Contains(got, `\x61`) {
		t.Fatalf("escaped token was retained: %s", got)
	}
}

func TestSyncPendingEmptyMacro(t *testing.T) {
	f, err := LoadMacroData("deps.bzl", "", "deps", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := string(f.Format())
	if !strings.Contains(got, "def deps():") || !strings.Contains(got, "pass") {
		t.Fatalf("macro missing: %s", got)
	}
}

func TestDirectEditsRefreshStatementIndexes(t *testing.T) {
	for _, syncFirst := range []bool{false, true} {
		f, err := LoadData("BUILD.bazel", "", []byte("filegroup(name = \"first\")\nfilegroup(name = \"second\")\n"))
		if err != nil {
			t.Fatal(err)
		}
		f.File.Stmt = append([]bzl.Expr{&bzl.CommentBlock{Comments: bzl.Comments{After: []bzl.Comment{{Token: "# license"}}}}}, f.File.Stmt...)
		f.MarkModified()
		if syncFirst {
			f.Sync()
		}
		f.Rules[1].Delete()
		got := string(f.Format())
		if !strings.Contains(got, "first") || strings.Contains(got, "second") {
			t.Fatalf("deleted wrong rule: %s", got)
		}
	}
}

func TestDefaultSortedAttrsArePerRule(t *testing.T) {
	a, b := NewRule("custom", "a"), NewRule("custom", "b")
	keys := a.SortedAttrs()
	keys[1] = "args"
	a.SetSortedAttrs(keys)
	if !reflect.DeepEqual(b.SortedAttrs(), []string{"deps", "srcs"}) {
		t.Fatalf("defaults changed: %v", b.SortedAttrs())
	}
}

func TestMergeTracksCommentRemovalWithSharedRHS(t *testing.T) {
	old := RemoveNoopKeepComments
	RemoveNoopKeepComments = true
	defer func() { RemoveNoopKeepComments = old }()
	f, err := LoadData("BUILD.bazel", "", []byte("package(default_visibility = VIS,  # keep\n features = [\"foo\"])\n"))
	if err != nil {
		t.Fatal(err)
	}
	src := NewRule("package", "")
	src.SetAttr("default_visibility", f.Rules[0].Attr("default_visibility"))
	if err := MergeRules(src, f.Rules[0], map[string]bool{"default_visibility": true}, f.Path); err != nil {
		t.Fatal(err)
	}
	if !f.IsModified() {
		t.Fatal("comment removal was not tracked")
	}
	if got := string(f.Format()); strings.Contains(got, "# keep") {
		t.Fatalf("keep retained: %s", got)
	}
}

type inPlaceListMerger struct{}

func (inPlaceListMerger) BzlExpr() bzl.Expr { return &bzl.ListExpr{} }
func (inPlaceListMerger) Merge(other bzl.Expr) bzl.Expr {
	list := other.(*bzl.ListExpr)
	list.List = append(list.List, &bzl.StringExpr{Value: "new"})
	return list
}
func TestInPlaceMergeMarksFileModified(t *testing.T) {
	f, err := LoadData("BUILD.bazel", "", []byte("custom(name = \"target\", values = [\"old\"])\n"))
	if err != nil {
		t.Fatal(err)
	}
	src := NewRule("custom", "target")
	src.SetAttr("values", inPlaceListMerger{})
	if err := MergeRules(src, f.Rules[0], map[string]bool{"values": true}, f.Path); err != nil {
		t.Fatal(err)
	}
	if !f.IsModified() {
		t.Fatal("in-place merge was not tracked")
	}
}

func TestSyncAfterFormattingReordersLoads(t *testing.T) {
	f, err := LoadData("BUILD.bazel", "", []byte("load(\"//:z.bzl\", \"unused\")\nload(\"//:a.bzl\", \"used\")\nused(name = \"target\")\n"))
	if err != nil {
		t.Fatal(err)
	}
	f.Format()
	for _, load := range f.Loads {
		if load.Name() == "//:z.bzl" {
			load.Delete()
		}
	}
	if got := string(f.Format()); !strings.Contains(got, "//:a.bzl") || strings.Contains(got, "//:z.bzl") {
		t.Fatalf("deleted wrong load after formatting: %s", got)
	}
}

func TestSyncPreservesDuplicateStatementPositions(t *testing.T) {
	f, err := LoadData("BUILD.bazel", "", []byte("filegroup(name = \"first\")\nfilegroup(name = \"second\")\n"))
	if err != nil {
		t.Fatal(err)
	}
	f.File.Stmt = append(f.File.Stmt, f.File.Stmt[0])
	f = ScanAST("", f.File)
	f.Rules[0].Delete()
	f.MarkModified()
	got := string(f.Format())
	if strings.Count(got, `"first"`) != 1 || strings.Index(got, `"first"`) < strings.Index(got, `"second"`) {
		t.Fatalf("statement move was undone: %s", got)
	}
}

func TestEqualScalarMergeDetachesSharedSyntax(t *testing.T) {
	f, err := LoadData("BUILD.bazel", "", []byte(`manifest(name = "target", text = "//p:p")`))
	if err != nil {
		t.Fatal(err)
	}
	group := NewRule("filegroup", "files")
	group.SetAttr("srcs", []bzl.Expr{f.Rules[0].Attr("text")})
	group.Insert(f)
	generated := NewRule("manifest", "target")
	generated.SetAttr("text", "//p:p")
	if err := MergeRules(generated, f.Rules[0], map[string]bool{"text": true}, f.Path); err != nil {
		t.Fatal(err)
	}
	f.Format()
	if got := f.Rules[0].AttrString("text"); got != "//p:p" {
		t.Fatalf("formatting another rule changed manifest text to %q", got)
	}
}

func TestEqualListMergeDetachesBackingSlice(t *testing.T) {
	f, err := LoadData("BUILD.bazel", "", []byte(`macro(name = "owner", layers = ["z.txt", "a.txt"])`))
	if err != nil {
		t.Fatal(err)
	}
	generated := &bzl.ListExpr{List: []bzl.Expr{&bzl.StringExpr{Value: "z.txt"}, &bzl.StringExpr{Value: "a.txt"}}}
	group := NewRule("filegroup", "files")
	group.SetAttr("srcs", MergeList(generated, f.Rules[0].Attr("layers")))
	group.Insert(f)
	f.Format()
	if got := f.Rules[0].AttrStrings("layers"); !reflect.DeepEqual(got, []string{"z.txt", "a.txt"}) {
		t.Fatalf("sorting another rule changed macro layers to %v", got)
	}
}

func TestEqualMergeKeepsFileUnmodified(t *testing.T) {
	for _, value := range []any{"text", []string{"a.txt", "b.txt"}} {
		original := EmptyFile("BUILD.bazel", "")
		r := NewRule("custom", "target")
		r.SetAttr("value", value)
		r.Insert(original)
		f, err := LoadData("BUILD.bazel", "", original.Format())
		if err != nil {
			t.Fatal(err)
		}
		generated := NewRule("custom", "target")
		generated.SetAttr("value", value)
		if err := MergeRules(generated, f.Rules[0], map[string]bool{"value": true}, f.Path); err != nil {
			t.Fatal(err)
		}
		if f.IsModified() {
			t.Fatalf("equal merge marked file modified for %v", value)
		}
	}
}

func TestSortedListMergeDetachesBackingSlice(t *testing.T) {
	dst := &bzl.ListExpr{List: []bzl.Expr{&bzl.StringExpr{Value: "a.txt"}, &bzl.StringExpr{Value: "z.txt"}}}
	merged := MergeList(dst, dst)
	merged.List[0], merged.List[1] = merged.List[1], merged.List[0]
	if got := dst.List[0].(*bzl.StringExpr).Value; got != "a.txt" {
		t.Fatalf("editing merged list reordered the original: first = %q", got)
	}
}

func TestSyncMatchesDuplicateOccurrencesAfterDirectEdits(t *testing.T) {
	f, err := LoadData("BUILD.bazel", "", []byte("report()\nfilegroup(name = \"settings\")\n"))
	if err != nil {
		t.Fatal(err)
	}
	f.File.Stmt = append([]bzl.Expr{f.File.Stmt[1]}, f.File.Stmt...)
	f = ScanAST("", f.File)
	original := f.Rules[2]
	f.File.Stmt = append([]bzl.Expr{
		&bzl.CommentBlock{Comments: bzl.Comments{After: []bzl.Comment{{Token: "# license"}}}},
		&bzl.StringExpr{Value: "Package documentation"},
	}, f.File.Stmt...)
	f.MarkModified()
	f.Sync()
	original.Delete()
	got := string(f.Format())
	if strings.Count(got, `name = "settings"`) != 1 || strings.Index(got, "filegroup(") > strings.Index(got, "report(") {
		t.Fatalf("deleted the moved occurrence instead of the original: %s", got)
	}
}

func TestSyncPreservesInsertedOccurrenceOrderAfterFormatting(t *testing.T) {
	f, err := LoadData("BUILD.bazel", "", []byte(`package(default_visibility = ["//visibility:public"])
load("//:assets.bzl", "COMMON")
FILES = COMMON + ["guide.md"]
filegroup(name = "docs", srcs = FILES)
`))
	if err != nil {
		t.Fatal(err)
	}
	original := f.Rules[1]
	staged := ScanAST(f.Pkg, f.File).Rules[1]
	staged.InsertAt(f, 2)
	f.Format()
	f.Sync()
	if original.Index() != 4 || staged.Index() != 2 {
		t.Fatalf("duplicate occurrence indices swapped: original = %d, staged = %d", original.Index(), staged.Index())
	}
}
