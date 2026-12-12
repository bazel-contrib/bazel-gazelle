/* Copyright 2026 The Bazel Authors. All rights reserved.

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

package rule_test

import (
	"strings"
	"testing"

	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	bzl "github.com/bazel-contrib/buildtools/v10/build"
)

func TestMergeRules(t *testing.T) {
	t.Run("private attributes are merged", func(t *testing.T) {
		src := rule.NewRule("go_library", "go_default_library")
		privateAttrKey := "_my_private_attr"
		privateAttrVal := "private_value"
		src.SetPrivateAttr(privateAttrKey, privateAttrVal)
		dst := rule.NewRule("go_library", "go_default_library")
		rule.MergeRules(src, dst, map[string]bool{}, "")
		if dst.PrivateAttr(privateAttrKey).(string) != privateAttrVal {
			t.Fatalf("private attributes are merged: got %v; want %s",
				dst.PrivateAttr(privateAttrKey), privateAttrVal)
		}
	})
}

func TestMergeRules_ReturnsMergeError(t *testing.T) {
	srcFile, err := rule.LoadData("current/BUILD.bazel", "", []byte(`go_library(name = "lib", srcs = ["foo.go"])`))
	if err != nil {
		t.Fatal(err)
	}
	dstFile, err := rule.LoadData("previous/BUILD.bazel", "", []byte(`go_library(name = "lib", srcs = glob(["*.go"]))`))
	if err != nil {
		t.Fatal(err)
	}
	src, dst := srcFile.Rules[0], dstFile.Rules[0]

	err = rule.MergeRules(src, dst, map[string]bool{"srcs": true}, dstFile.Path)
	if err == nil {
		t.Fatal("MergeRules returned nil; want merge error")
	}
	if !strings.Contains(err.Error(), "previous/BUILD.bazel:") || !strings.Contains(err.Error(), "could not merge expression") {
		t.Fatalf("MergeRules error = %q; want location and merge error", err)
	}
	if got := bzl.FormatString(dst.Attr("srcs")); got != `glob(["*.go"])` {
		t.Fatalf("dst srcs = %s; want existing glob expression preserved", got)
	}
}

func TestMergeRules_WithSortedStringAttr(t *testing.T) {
	t.Run("sorted string attributes are merged to empty rule", func(t *testing.T) {
		src := rule.NewRule("go_library", "go_default_library")
		sortedStringAttrKey := "deps"
		sortedStringAttrVal := rule.SortedStrings{"@qux", "//foo:bar", "//foo:baz"}
		src.SetAttr(sortedStringAttrKey, sortedStringAttrVal)
		dst := rule.NewRule("go_library", "go_default_library")
		rule.MergeRules(src, dst, map[string]bool{}, "")

		valExpr, ok := dst.Attr(sortedStringAttrKey).(*bzl.ListExpr)
		if !ok {
			t.Fatalf("sorted string attributes invalid: got %v; want *bzl.ListExpr",
				dst.Attr(sortedStringAttrKey))
		}

		expected := []string{"//foo:bar", "//foo:baz", "@qux"}
		for i, v := range valExpr.List {
			if v.(*bzl.StringExpr).Value != expected[i] {
				t.Fatalf("sorted string attributes are merged: got %v; want %v",
					v.(*bzl.StringExpr).Value, expected[i])
			}
		}
	})

	t.Run("sorted string attributes are merged to non-empty rule", func(t *testing.T) {
		src := rule.NewRule("go_library", "go_default_library")
		sortedStringAttrKey := "deps"
		sortedStringAttrVal := rule.SortedStrings{"@qux", "//foo:bar", "//foo:baz"}
		src.SetAttr(sortedStringAttrKey, sortedStringAttrVal)
		dst := rule.NewRule("go_library", "go_default_library")
		dst.SetAttr(sortedStringAttrKey, rule.SortedStrings{"@qux", "//foo:bar", "//bacon:eggs"})
		rule.MergeRules(src, dst, map[string]bool{"deps": true}, "")

		valExpr, ok := dst.Attr(sortedStringAttrKey).(*bzl.ListExpr)
		if !ok {
			t.Fatalf("sorted string attributes are merged: got %v; want *bzl.ListExpr",
				dst.Attr(sortedStringAttrKey))
		}

		expected := []string{"//foo:bar", "//foo:baz", "@qux"}
		for i, v := range valExpr.List {
			if v.(*bzl.StringExpr).Value != expected[i] {
				t.Fatalf("sorted string attributes are merged: got %v; want %v",
					v.(*bzl.StringExpr).Value, expected[i])
			}
		}
	})
	t.Run("delete existing sorted strings", func(t *testing.T) {
		src := rule.NewRule("go_library", "go_default_library")
		sortedStringAttrKey := "deps"
		dst := rule.NewRule("go_library", "go_default_library")
		sortedStringAttrVal := rule.SortedStrings{"@qux", "//foo:bar", "//foo:baz"}
		dst.SetAttr(sortedStringAttrKey, sortedStringAttrVal)
		rule.MergeRules(src, dst, map[string]bool{"deps": true}, "")

		if dst.Attr(sortedStringAttrKey) != nil {
			t.Fatalf("delete existing sorted strings: got %v; want nil",
				dst.Attr(sortedStringAttrKey))
		}
	})

	t.Run("empty sorted strings delete existing sorted strings", func(t *testing.T) {
		src := rule.NewRule("go_library", "go_default_library")
		src.SetAttr("deps", rule.SortedStrings{})
		dst := rule.NewRule("go_library", "go_default_library")
		dst.SetAttr("deps", rule.SortedStrings{"//foo:bar"})
		rule.MergeRules(src, dst, map[string]bool{"deps": true}, "")

		if dst.Attr("deps") != nil {
			t.Fatalf("got %#v; want nil",
				dst.Attr("deps"))
		}
	})
}

func TestMergeRules_WithUnsortedStringAttr(t *testing.T) {
	t.Run("unsorted string attributes are merged to empty rule", func(t *testing.T) {
		src := rule.NewRule("go_library", "go_default_library")
		sortedStringAttrKey := "deps"
		sortedStringAttrVal := rule.UnsortedStrings{"@qux", "//foo:bar", "//foo:baz"}
		src.SetAttr(sortedStringAttrKey, sortedStringAttrVal)
		dst := rule.NewRule("go_library", "go_default_library")
		rule.MergeRules(src, dst, map[string]bool{}, "")

		valExpr, ok := dst.Attr(sortedStringAttrKey).(*bzl.ListExpr)
		if !ok {
			t.Fatalf("sorted string attributes invalid: got %v; want *bzl.ListExpr",
				dst.Attr(sortedStringAttrKey))
		}

		expected := []string{"@qux", "//foo:bar", "//foo:baz"}
		for i, v := range valExpr.List {
			if v.(*bzl.StringExpr).Value != expected[i] {
				t.Fatalf("unsorted string attributes are merged: got %v; want %v",
					v.(*bzl.StringExpr).Value, expected[i])
			}
		}
	})

	t.Run("unsorted string attributes are merged to non-empty rule", func(t *testing.T) {
		src := rule.NewRule("go_library", "go_default_library")
		sortedStringAttrKey := "deps"
		sortedStringAttrVal := rule.UnsortedStrings{"@qux", "//foo:bar", "//foo:baz"}
		src.SetAttr(sortedStringAttrKey, sortedStringAttrVal)
		dst := rule.NewRule("go_library", "go_default_library")
		dst.SetAttr(sortedStringAttrKey, rule.UnsortedStrings{"@qux", "//foo:bar", "//bacon:eggs"})
		rule.MergeRules(src, dst, map[string]bool{"deps": true}, "")

		valExpr, ok := dst.Attr(sortedStringAttrKey).(*bzl.ListExpr)
		if !ok {
			t.Fatalf("unsorted string attributes are merged: got %v; want *bzl.ListExpr",
				dst.Attr(sortedStringAttrKey))
		}

		expected := []string{"@qux", "//foo:bar", "//foo:baz"}
		for i, v := range valExpr.List {
			if v.(*bzl.StringExpr).Value != expected[i] {
				t.Fatalf("unsorted string attributes are merged: got %v; want %v",
					v.(*bzl.StringExpr).Value, expected[i])
			}
		}
	})

	t.Run("empty unsorted strings delete existing unsorted strings", func(t *testing.T) {
		src := rule.NewRule("go_library", "go_default_library")
		src.SetAttr("deps", rule.UnsortedStrings{})
		dst := rule.NewRule("go_library", "go_default_library")
		dst.SetAttr("deps", rule.UnsortedStrings{"//foo:bar"})
		rule.MergeRules(src, dst, map[string]bool{"deps": true}, "")

		if dst.Attr("deps") != nil {
			t.Fatalf("got %#v; want nil",
				dst.Attr("deps"))
		}
	})
}

func TestMergeRules_DictWithExplicitEmptyList(t *testing.T) {
	const want = `{
    "@platforms//os:linux": [],
    "//conditions:default": ["//lib"],
}`

	srcDict := &bzl.DictExpr{List: []*bzl.KeyValueExpr{
		{
			Key:   &bzl.StringExpr{Value: "@platforms//os:linux"},
			Value: &bzl.ListExpr{List: []bzl.Expr{}},
		},
		{
			Key:   &bzl.StringExpr{Value: "//conditions:default"},
			Value: &bzl.ListExpr{List: []bzl.Expr{&bzl.StringExpr{Value: "//lib"}}},
		},
	}}

	for _, tc := range []struct {
		desc    string
		dstDict *bzl.DictExpr
	}{
		{
			desc: "explicit_empty_list_preserved",
			dstDict: &bzl.DictExpr{List: []*bzl.KeyValueExpr{
				{
					Key:   &bzl.StringExpr{Value: "@platforms//os:linux"},
					Value: &bzl.ListExpr{List: []bzl.Expr{}},
				},
			}},
		},
		{
			desc:    "dst_nil_returns_src",
			dstDict: nil,
		},
		{
			desc: "dst_default_only_merged",
			dstDict: &bzl.DictExpr{List: []*bzl.KeyValueExpr{
				{
					Key:   &bzl.StringExpr{Value: "//conditions:default"},
					Value: &bzl.ListExpr{List: []bzl.Expr{&bzl.StringExpr{Value: "//other"}}},
				},
			}},
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			merged, err := rule.MergeDict(srcDict, tc.dstDict)
			if err != nil {
				t.Fatalf("MergeDict: %v", err)
			}
			if merged == nil {
				t.Fatalf("MergeDict: got nil; want non-nil dict")
			}
			got := bzl.FormatString(merged)
			if got != want {
				t.Errorf("MergeDict: got %s; want %s", got, want)
			}
		})
	}
}

func TestMergeRules_SelectStringListValueWithExplicitEmptyList(t *testing.T) {
	const (
		ruleKind = "foo"
		ruleName = "bar"
		want     = `select({
    "@platforms//os:linux": [],
    "//conditions:default": ["//lib"],
})`
	)
	mergeable := map[string]bool{"deps": true}
	srcRule := rule.NewRule(ruleKind, ruleName)
	srcRule.SetAttr("deps", rule.SelectStringListValue{
		"@platforms//os:linux": {},
		"//conditions:default": {"//lib"},
	})

	for _, tc := range []struct {
		desc    string
		dstDeps rule.SelectStringListValue
	}{
		{
			desc: "explicit_empty_list_preserved",
			dstDeps: rule.SelectStringListValue{
				"@platforms//os:linux": {},
			},
		},
		{
			desc:    "dst_nil_returns_src",
			dstDeps: nil,
		},
		{
			desc: "dst_default_only_merged",
			dstDeps: rule.SelectStringListValue{
				"//conditions:default": {"//other"},
			},
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			dstRule := rule.NewRule(ruleKind, ruleName)
			dstRule.SetAttr("deps", tc.dstDeps)
			rule.MergeRules(srcRule, dstRule, mergeable, "")
			got := bzl.FormatString(dstRule.Attr("deps"))
			if got != want {
				t.Errorf("MergeRules: got %s; want %s", got, want)
			}
		})
	}
}

func TestMergeRules_OpaqueCall(t *testing.T) {
	mergeable := map[string]bool{"deps": true}
	srcRule := rule.NewRule("go_library", "lib")
	srcRule.SetAttr("deps", []string{"//a", "//b"})

	dstFile, err := rule.LoadData("BUILD.bazel", "", []byte(`go_library(
    name = "lib",
    deps = ["//old"] + on_windows(["//win"], ["//other"]),
)`))
	if err != nil {
		t.Fatal(err)
	}
	dstRule := dstFile.Rules[0]

	const want = `[
    "//a",
    "//b",
] + on_windows(
    ["//win"],
    ["//other"],
)`
	// The second merge checks that the result is stable.
	for _, pass := range []string{"first", "second"} {
		if err := rule.MergeRules(srcRule, dstRule, mergeable, "BUILD.bazel"); err != nil {
			t.Fatalf("%s MergeRules: %v", pass, err)
		}
		got := bzl.FormatString(dstRule.Attr("deps"))
		if got != want {
			t.Errorf("%s MergeRules: got %s; want %s", pass, got, want)
		}
	}
}

func TestMergeRules_GlobCallIsNotOpaque(t *testing.T) {
	mergeable := map[string]bool{"deps": true}
	for _, tc := range []struct {
		name, call string
		wantErr    bool
	}{
		{name: "glob", call: `glob(["*.go"])`, wantErr: true},
		{name: "parenthesized glob", call: `(glob)(["*.go"])`, wantErr: true},
		{name: "other call", call: `foo(["*.go"])`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srcRule := rule.NewRule("go_library", "lib")
			srcRule.SetAttr("deps", []string{"//a"})
			dstFile, err := rule.LoadData("BUILD.bazel", "", []byte(`go_library(name = "lib", deps = ["//old"] + `+tc.call+`)`))
			if err != nil {
				t.Fatal(err)
			}
			dstRule := dstFile.Rules[0]
			want := `["//old"] + ` + tc.call
			if !tc.wantErr {
				want = "[\n    \"//a\",\n] + " + tc.call
			}

			err = rule.MergeRules(srcRule, dstRule, mergeable, "BUILD.bazel")
			if (err != nil) != tc.wantErr {
				t.Fatalf("MergeRules error = %v; want error: %v", err, tc.wantErr)
			}
			if got := bzl.FormatString(dstRule.Attr("deps")); got != want {
				t.Errorf("deps = %s; want %s", got, want)
			}
		})
	}
}

func TestMergeRules_UnsupportedExpressionsArePreserved(t *testing.T) {
	mergeable := map[string]bool{"deps": true}
	for _, tc := range []struct {
		name, expr string
	}{
		{name: "non-plus operator", expr: `optional_deps() * enabled_count()`},
		{name: "bare ident", expr: `DEPS`},
		{name: "ident operand", expr: `EXTRA_DEPS + foo(["//custom"])`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srcRule := rule.NewRule("go_library", "lib")
			srcRule.SetAttr("deps", []string{"//generated"})
			dstFile, err := rule.LoadData("BUILD.bazel", "", []byte(`go_library(name = "lib", deps = `+tc.expr+`)`))
			if err != nil {
				t.Fatal(err)
			}
			dstRule := dstFile.Rules[0]

			if err := rule.MergeRules(srcRule, dstRule, mergeable, "BUILD.bazel"); err == nil {
				t.Error("MergeRules succeeded; want error")
			}
			if got := bzl.FormatString(dstRule.Attr("deps")); got != tc.expr {
				t.Errorf("deps = %s; want unchanged %s", got, tc.expr)
			}
		})
	}
}

func TestMergeRules_SourceOpaqueCallIsRejected(t *testing.T) {
	mergeable := map[string]bool{"deps": true}
	srcFile, err := rule.LoadData("BUILD.bazel", "", []byte(`go_library(name = "lib", deps = foo(["//required"]))`))
	if err != nil {
		t.Fatal(err)
	}
	dstFile, err := rule.LoadData("BUILD.bazel", "", []byte(`go_library(name = "lib", deps = ["//old"])`))
	if err != nil {
		t.Fatal(err)
	}
	dstRule := dstFile.Rules[0]
	if err := rule.MergeRules(srcFile.Rules[0], dstRule, mergeable, "BUILD.bazel"); err == nil {
		t.Error("MergeRules succeeded; want error")
	}
	if got, want := bzl.FormatString(dstRule.Attr("deps")), `["//old"]`; got != want {
		t.Errorf("deps = %s; want unchanged %s", got, want)
	}
}

func TestFlattenExpr_KeepsOpaqueCalls(t *testing.T) {
	const src = `["a.go"] + on_windows([":generated_win"], [])`
	f, err := bzl.ParseBuild("BUILD.bazel", []byte(`x(srcs = `+src+`)`))
	if err != nil {
		t.Fatal(err)
	}
	call := f.Stmt[0].(*bzl.CallExpr)
	e := call.List[0].(*bzl.AssignExpr).RHS
	want := bzl.FormatString(e)
	if got := bzl.FormatString(rule.FlattenExpr(e)); got != want {
		t.Errorf("FlattenExpr = %s; want unchanged %s", got, want)
	}
}

func TestMergeRules_ParenthesizedExpression(t *testing.T) {
	mergeable := map[string]bool{"deps": true}
	srcRule := rule.NewRule("go_library", "lib")
	srcRule.SetAttr("deps", []string{"//a"})
	dstFile, err := rule.LoadData("BUILD.bazel", "", []byte(`go_library(
    name = "lib",
    deps = (["//old"] + select({"@io_bazel_rules_go//go/platform:windows": ["//win"]})),
)`))
	if err != nil {
		t.Fatal(err)
	}
	dstRule := dstFile.Rules[0]
	if err := rule.MergeRules(srcRule, dstRule, mergeable, "BUILD.bazel"); err != nil {
		t.Fatalf("MergeRules: %v", err)
	}
	// The generated attribute has no select, so the stale one is dropped as
	// it would be without the parentheses.
	if got, want := bzl.FormatString(dstRule.Attr("deps")), `["//a"]`; got != want {
		t.Errorf("deps = %s; want %s", got, want)
	}
}
