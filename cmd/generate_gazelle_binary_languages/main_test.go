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

package main

import (
	"go/build"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUniquePackageName(t *testing.T) {
	counts := map[string]int{
		"language": 1,
		"compat":   1,
	}
	got := []string{
		uniquePackageName("proto", counts),
		uniquePackageName("proto", counts),
		uniquePackageName("proto_2", counts),
		uniquePackageName("proto", counts),
		uniquePackageName("language", counts),
	}
	want := []string{"proto", "proto_2", "proto_2_2", "proto_3", "language_2"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("uniquePackageName call %d: got %q, want %q", i+1, got[i], want[i])
		}
	}
}

func TestGenerateOutputReservedPackageName(t *testing.T) {
	out := string(generateOutput([]extension{{
		ImportPath: "example.com/language",
		PkgName:    "language",
		LocalName:  "language_2",
		FuncName:   "NewLanguage",
	}}))

	if !strings.Contains(out, `language_2 "example.com/language"`) {
		t.Errorf("output missing aliased import:\n%s", out)
	}
	if !strings.Contains(out, "language_2.NewLanguage(),") {
		t.Errorf("output missing aliased call:\n%s", out)
	}
}

func TestGenerateOutputWithCompat(t *testing.T) {
	out := string(generateOutput([]extension{{
		ImportPath: "example.com/foo",
		PkgName:    "foo",
		LocalName:  "foo",
		FuncName:   "NewLanguage",
		CompatWrap: true,
	}}))

	for _, want := range []string{
		`"github.com/bazel-contrib/bazel-gazelle/v2/language"`,
		`"github.com/bazel-contrib/bazel-gazelle/v2/compat"`,
		"compat.LanguageV2(foo.NewLanguage()),",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestGenerateOutputNative(t *testing.T) {
	out := string(generateOutput([]extension{{
		ImportPath: "example.com/foo",
		PkgName:    "foo",
		LocalName:  "foo",
		FuncName:   "NewV2",
	}}))

	if strings.Contains(out, "compat") {
		t.Errorf("native v2 output should not import compat:\n%s", out)
	}
	if !strings.Contains(out, "foo.NewV2(),") {
		t.Errorf("output missing foo.NewV2():\n%s", out)
	}
}

const (
	v1Source = `package foo

import "github.com/bazelbuild/bazel-gazelle/language"

func NewLanguage() language.Language { return nil }
`
	v2Source = `package foo

import "github.com/bazel-contrib/bazel-gazelle/v2/language"

func NewV2() language.Language { return nil }
`
)

func TestRun(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		// noCgo disables cgo.
		noCgo bool
		// want is the expected call to the constructor.
		want string
		// wantErr is part of the expected error message.
		wantErr string
	}{
		{
			name:  "v1",
			files: map[string]string{"lang.go": v1Source},
			want:  "compat.LanguageV2(foo.NewLanguage()),",
		},
		{
			name:  "v2",
			files: map[string]string{"lang.go": v2Source},
			want:  "\t\tfoo.NewV2(),",
		},
		{
			name:  "v2 is preferred",
			files: map[string]string{"v1.go": v1Source, "v2.go": v2Source},
			want:  "\t\tfoo.NewV2(),",
		},
		{
			name: "renamed import",
			files: map[string]string{"lang.go": `package foo

import languagev1 "github.com/bazelbuild/bazel-gazelle/language"

func NewLanguage() languagev1.Language { return nil }
`},
			want: "compat.LanguageV2(foo.NewLanguage()),",
		},
		{
			name: "imports are not available",
			files: map[string]string{"lang.go": `package foo

import (
	"C"
	"example.com/missing"
	"fmt"

	"github.com/bazelbuild/bazel-gazelle/language"
)

type lang struct {
	missing.Base
	size C.int
}

func NewLanguage() language.Language { return &lang{Base: missing.New(fmt.Sprint())} }
`},
			want: "compat.LanguageV2(foo.NewLanguage()),",
		},
		{
			name: "files that are not built",
			files: map[string]string{
				"a.c": "int a;",
				"a_other.go": `//go:build !test_tag

package foo

import "github.com/bazel-contrib/bazel-gazelle/v2/language"

func NewV2() language.Language { return nil }
`,
				"gen.go": `//go:build ignore

package main

func main() {}
`,
				"lang.go": "//go:build test_tag\n\n" + v1Source,
			},
			want: "compat.LanguageV2(foo.NewLanguage()),",
		},
		{
			name: "cgo file without cgo",
			files: map[string]string{
				"cgo.go": `package foo

import (
	"C"

	"github.com/bazel-contrib/bazel-gazelle/v2/language"
)

func NewV2() language.Language { return nil }
`,
				"lang.go": v1Source,
			},
			noCgo: true,
			want:  "compat.LanguageV2(foo.NewLanguage()),",
		},
		{
			name: "wrong Language type",
			files: map[string]string{"lang.go": `package foo

import "github.com/bazel-contrib/bazel-gazelle/v2/language"

func NewLanguage() language.Language { return nil }
`},
			wantErr: "package example.com/foo: no NewV2() or NewLanguage() function",
		},
		{
			name:    "syntax error",
			files:   map[string]string{"lang.go": "package foo\n\nfunc"},
			wantErr: "lang.go:3:5: ",
		},
		{
			name:    "no Go files",
			files:   map[string]string{"foo.c": "int foo;"},
			wantErr: "package example.com/foo: no NewV2() or NewLanguage() function",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			outPath := filepath.Join(dir, "out.go")
			args := []string{"-o", outPath, "-tags", "other_tag,test_tag", "-importpath", "example.com/foo"}
			for _, name := range slices.Sorted(maps.Keys(tc.files)) {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(tc.files[name]), 0o666); err != nil {
					t.Fatal(err)
				}
				args = append(args, "-src", path)
			}

			defer func(enabled bool) { build.Default.CgoEnabled = enabled }(build.Default.CgoEnabled)
			build.Default.CgoEnabled = !tc.noCgo
			err := run(args)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got error %v; want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{`"example.com/foo"`, tc.want} {
				if !strings.Contains(string(out), want) {
					t.Errorf("output missing %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestRunMultipleLanguages(t *testing.T) {
	dir := t.TempDir()
	v1Path := filepath.Join(dir, "v1.go")
	v2Path := filepath.Join(dir, "v2.go")
	outPath := filepath.Join(dir, "out.go")
	for path, content := range map[string]string{v1Path: v1Source, v2Path: v2Source} {
		if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{
		"-o", outPath,
		"-importpath", "example.com/b/foo", "-src", v2Path,
		"-importpath", "example.com/a/foo", "-src", v1Path,
	}
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	want := `// Code generated by generate_gazelle_binary_languages; DO NOT EDIT.

package main

import (
	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"example.com/b/foo"
	foo_2 "example.com/a/foo"
)

func init() {
	languages = []language.Language{
		foo.NewV2(),
		compat.LanguageV2(foo_2.NewLanguage()),
	}
}
`
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
