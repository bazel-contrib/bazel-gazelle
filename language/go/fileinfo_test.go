/* Copyright 2017 The Bazel Authors. All rights reserved.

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
	"bufio"
	"bytes"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestOtherFileInfo(t *testing.T) {
	dir := "."
	for _, tc := range []struct {
		desc, name, source string
		wantTags           *buildTags
	}{
		{
			"empty file",
			"foo.c",
			"",
			nil,
		},
		{
			"tags file",
			"foo.c",
			`// +build foo bar
// +build baz,!ignore

`,
			&buildTags{
				expr:    mustParseBuildTag(t, "(foo || bar) && (baz && !ignore)"),
				rawTags: []string{"foo", "bar", "baz", "ignore"},
			},
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			if err := os.WriteFile(tc.name, []byte(tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(tc.name)

			got := otherFileInfo(filepath.Join(dir, tc.name))

			// Only check that we can extract tags. Everything else is covered
			// by other tests.
			if diff := cmp.Diff(tc.wantTags, got.tags, fileInfoCmpOption); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}
		})
	}
}

var fi fileInfo

func BenchmarkFileNameInfo(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		fi = fileNameInfo("path/to/foo_linux_amd64.go")
		fi = fileNameInfo("path/to/foo_linux.go")
		fi = fileNameInfo("path/to/foo_linux_amd64_test.go")
		fi = fileNameInfo("foo_amd64.s")
	}
}

func TestFileNameInfo(t *testing.T) {
	for _, tc := range []struct {
		desc, name string
		want       fileInfo
	}{
		{
			"simple go file",
			"simple.go",
			fileInfo{
				ext: goExt,
			},
		},
		{
			"simple go test",
			"foo_test.go",
			fileInfo{
				ext:    goExt,
				isTest: true,
			},
		},
		{
			"test source",
			"test.go",
			fileInfo{
				ext:    goExt,
				isTest: false,
			},
		},
		{
			"_test source",
			"_test.go",
			fileInfo{
				ext: unknownExt,
			},
		},
		{
			"source with goos",
			"foo_linux.go",
			fileInfo{
				ext:  goExt,
				goos: "linux",
			},
		},
		{
			"source with goarch",
			"foo_amd64.go",
			fileInfo{
				ext:    goExt,
				goarch: "amd64",
			},
		},
		{
			"source with goos then goarch",
			"foo_linux_amd64.go",
			fileInfo{
				ext:    goExt,
				goos:   "linux",
				goarch: "amd64",
			},
		},
		{
			"source with goarch then goos",
			"foo_amd64_linux.go",
			fileInfo{
				ext:  goExt,
				goos: "linux",
			},
		},
		{
			"test with goos and goarch",
			"foo_linux_amd64_test.go",
			fileInfo{
				ext:    goExt,
				goos:   "linux",
				goarch: "amd64",
				isTest: true,
			},
		},
		{
			"test then goos",
			"foo_test_linux.go",
			fileInfo{
				ext:  goExt,
				goos: "linux",
			},
		},
		{
			"goos source",
			"linux.go",
			fileInfo{
				ext:  goExt,
				goos: "",
			},
		},
		{
			"goarch source",
			"amd64.go",
			fileInfo{
				ext:    goExt,
				goarch: "",
			},
		},
		{
			"goos test",
			"linux_test.go",
			fileInfo{
				ext:    goExt,
				goos:   "",
				isTest: true,
			},
		},
		{
			"c file",
			"foo_test.cxx",
			fileInfo{
				ext:    cExt,
				isTest: false,
			},
		},
		{
			"c os test file",
			"foo_linux_test.c",
			fileInfo{
				ext:    cExt,
				isTest: false,
				goos:   "linux",
			},
		},
		{
			"h file",
			"foo_linux.h",
			fileInfo{
				ext:  hExt,
				goos: "linux",
			},
		},
		{
			"go asm file",
			"foo_amd64.s",
			fileInfo{
				ext:    sExt,
				goarch: "amd64",
			},
		},
		{
			"c asm file",
			"foo.S",
			fileInfo{
				ext: csExt,
			},
		},
		{
			"unsupported file",
			"foo.m",
			fileInfo{
				ext: cExt,
			},
		},
		{
			"pgo (default) file",
			"default.pgo",
			fileInfo{
				ext: pgoExt,
			},
		},
		{
			"pgo (other) file",
			"notDefault.pgo",
			fileInfo{
				ext: pgoExt,
			},
		},
		{
			"ignored test file",
			"foo_test.py",
			fileInfo{
				isTest: false,
			},
		},
		{
			"ignored xtest file",
			"foo_xtest.py",
			fileInfo{
				isTest: false,
			},
		},
		{
			"ignored file",
			"foo.txt",
			fileInfo{
				ext: unknownExt,
			},
		},
		{
			"hidden file",
			".foo.go",
			fileInfo{
				ext: unknownExt,
			},
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			tc.want.name = tc.name
			tc.want.path = filepath.Join("dir", tc.name)
			got := fileNameInfo(tc.want.path)
			if diff := cmp.Diff(tc.want, got, fileInfoCmpOption); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}
		})
	}
}

func TestReadTags(t *testing.T) {
	for _, tc := range []struct {
		desc, source string
		want         *buildTags
	}{
		{
			"empty file",
			"",
			nil,
		},
		{
			"single comment without blank line",
			"// +build foo\npackage main",
			nil,
		},
		{
			"multiple comments without blank link",
			`// +build foo

// +build bar
package main

`,
			&buildTags{
				expr:    mustParseBuildTag(t, "foo"),
				rawTags: []string{"foo"},
			},
		},
		{
			"single comment",
			"// +build foo\n\n",
			&buildTags{
				expr:    mustParseBuildTag(t, "foo"),
				rawTags: []string{"foo"},
			},
		},
		{
			"multiple comments",
			`// +build foo
// +build bar

package main`,
			&buildTags{
				expr:    mustParseBuildTag(t, "foo && bar"),
				rawTags: []string{"foo", "bar"},
			},
		},
		{
			"multiple comments with blank",
			`// +build foo

// +build bar

package main`,
			&buildTags{
				expr:    mustParseBuildTag(t, "foo && bar"),
				rawTags: []string{"foo", "bar"},
			},
		},
		{
			"Basic go:build",
			`//go:build foo && bar

package main`,
			&buildTags{
				expr:    mustParseBuildTag(t, "foo && bar"),
				rawTags: []string{"foo", "bar"},
			},
		},
		{
			"Both go:build and +build",
			`//go:build foo && bar
// +build foo,bar

package main`,
			&buildTags{
				expr:    mustParseBuildTag(t, "foo && bar"),
				rawTags: []string{"foo", "bar"},
			},
		},
		{
			"comment with space",
			"  //   +build   foo   bar  \n\n",
			&buildTags{
				expr:    mustParseBuildTag(t, "foo || bar"),
				rawTags: []string{"foo", "bar"},
			},
		},
		{
			"comment without space",
			"//+build foo\n\n",
			&buildTags{
				expr:    mustParseBuildTag(t, "foo"),
				rawTags: []string{"foo"},
			},
		},
		{
			"CRLF",
			"// +build foo\r\n\r\npackage main\r\n",
			&buildTags{
				expr:    mustParseBuildTag(t, "foo"),
				rawTags: []string{"foo"},
			},
		},
		{
			"similar non-constraint",
			"// +buildsomething foo\n\n",
			nil,
		},
		{
			"slash star comment",
			"/* +build foo */\n\n",
			nil,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			f, err := os.CreateTemp(".", "TestReadTags")
			if err != nil {
				t.Fatal(err)
			}
			path := f.Name()
			defer os.Remove(path)

			if _, err := f.WriteString(tc.source); err != nil {
				t.Fatal(err)
			}

			if got, err := readTags(path); err != nil {
				t.Fatal(err)
			} else if diff := cmp.Diff(tc.want, got, fileInfoCmpOption); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}

			if got, err := readTagsFromContent([]byte(tc.source)); err != nil {
				t.Fatal(err)
			} else if diff := cmp.Diff(tc.want, got, fileInfoCmpOption); diff != "" {
				t.Errorf("readTagsFromContent (-want, +got): %s", diff)
			}
		})
	}
}

func TestReadTagsLongLine(t *testing.T) {
	for _, tc := range []struct {
		name       string
		lineLength int
		lineEnding string
		wantErr    bool
	}{
		{"LF below limit", bufio.MaxScanTokenSize - 1, "\n\n", false},
		{"LF at limit", bufio.MaxScanTokenSize, "\n\n", true},
		{"CRLF below limit", bufio.MaxScanTokenSize - 1, "\r\n\r\n", false},
		{"CRLF at limit", bufio.MaxScanTokenSize, "\r\n\r\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "foo.go")
			lineLength := tc.lineLength
			if tc.lineEnding[0] == '\r' {
				lineLength--
			}
			source := append([]byte("//"), bytes.Repeat([]byte{'x'}, lineLength-2)...)
			source = append(source, tc.lineEnding...)
			if err := os.WriteFile(path, source, 0o600); err != nil {
				t.Fatal(err)
			}

			_, err := readTags(path)
			if tc.wantErr && !errors.Is(err, bufio.ErrTooLong) {
				t.Fatalf("readTags error: %v; want %v", err, bufio.ErrTooLong)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("readTags error: %v", err)
			}
		})
	}
}

func TestReadTagsFromContentErrors(t *testing.T) {
	for _, source := range []string{
		"//go:build linux\n//go:build darwin\n\npackage foo\n",
		"//go:build linux &&\n\npackage foo\n",
	} {
		path := filepath.Join(t.TempDir(), "foo.go")
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}

		_, pathErr := readTags(path)
		_, contentErr := readTagsFromContent([]byte(source))
		if pathErr == nil || contentErr == nil {
			t.Fatalf("readTags error: %v; readTagsFromContent error: %v", pathErr, contentErr)
		}
		if pathErr.Error() != contentErr.Error() {
			t.Errorf("readTags error %q; readTagsFromContent error %q", pathErr, contentErr)
		}
	}
}

func TestCheckConstraints(t *testing.T) {
	dir, err := os.MkdirTemp(os.Getenv("TEST_TEMPDIR"), "TestCheckConstraints")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	for _, tc := range []struct {
		desc                        string
		genericTags                 map[string]bool
		os, arch, filename, content string
		want                        bool
	}{
		{
			desc: "unconstrained",
			want: true,
		}, {
			desc:     "goos satisfied",
			filename: "foo_linux.go",
			os:       "linux",
			want:     true,
		}, {
			desc:     "goos unsatisfied",
			filename: "foo_linux.go",
			os:       "darwin",
			want:     false,
		}, {
			desc:     "goarch satisfied",
			filename: "foo_amd64.go",
			arch:     "amd64",
			want:     true,
		}, {
			desc:     "goarch unsatisfied",
			filename: "foo_amd64.go",
			arch:     "arm",
			want:     false,
		}, {
			desc:     "goos goarch satisfied",
			filename: "foo_linux_amd64.go",
			os:       "linux",
			arch:     "amd64",
			want:     true,
		}, {
			desc:     "goos goarch unsatisfied",
			filename: "foo_linux_amd64.go",
			os:       "darwin",
			arch:     "amd64",
			want:     false,
		}, {
			desc:     "unix filename on darwin",
			filename: "foo_unix.go",
			os:       "darwin",
			want:     true,
		}, {
			desc:     "unix filename on windows",
			filename: "foo_unix.go",
			os:       "windows",
			want:     true,
		}, {
			desc:     "non-unix tag on linux",
			filename: "foo_bar.go",
			os:       "darwin",
			content:  "//go:build !unix\n\npackage foo",
			want:     false,
		}, {
			desc:     "non-unix tag on windows",
			filename: "foo_bar.go",
			os:       "windows",
			content:  "//go:build !unix\n\npackage foo",
			want:     true,
		}, {
			desc:     "unix tag on windows",
			filename: "foo_bar.go",
			os:       "windows",
			content:  "//go:build unix\n\npackage foo",
			want:     false,
		}, {
			desc:     "unix tag on linux",
			filename: "foo_bar.go",
			os:       "linux",
			content:  "//go:build unix\n\npackage foo",
			want:     true,
		}, {
			desc:     "goos unsatisfied tags satisfied",
			filename: "foo_linux.go",
			content:  "// +build foo\n\npackage foo",
			want:     false,
		}, {
			desc:        "tags all satisfied",
			genericTags: map[string]bool{"a": true, "b": true},
			content:     "// +build a,b\n\npackage foo",
			want:        true,
		}, {
			desc:        "tags some satisfied",
			genericTags: map[string]bool{"a": true},
			content:     "// +build a,b\n\npackage foo",
			want:        false,
		}, {
			desc:    "tag unsatisfied negated",
			content: "// +build !a\n\npackage foo",
			want:    true,
		}, {
			desc:        "tag satisfied negated",
			genericTags: map[string]bool{"a": true},
			content:     "// +build !a\n\npackage foo",
			want:        true,
		}, {
			desc:    "tag double negative",
			content: "// +build !!a\n\npackage foo",
			want:    false,
		}, {
			desc:        "tag group and satisfied",
			genericTags: map[string]bool{"foo": true, "bar": true},
			content:     "// +build foo,bar\n\npackage foo",
			want:        true,
		}, {
			desc:        "tag group and unsatisfied",
			genericTags: map[string]bool{"foo": true},
			content:     "// +build foo,bar\n\npackage foo",
			want:        false,
		}, {
			desc:        "tag line or satisfied",
			genericTags: map[string]bool{"foo": true},
			content:     "// +build foo bar\n\npackage foo",
			want:        true,
		}, {
			desc:        "tag line or unsatisfied",
			genericTags: map[string]bool{"foo": true},
			content:     "// +build !foo bar\n\npackage foo",
			want:        true,
		}, {
			desc:        "tag lines and satisfied",
			genericTags: map[string]bool{"foo": true, "bar": true},
			content: `
// +build foo
// +build bar

package foo`,
			want: true,
		}, {
			desc:        "tag lines and unsatisfied",
			genericTags: map[string]bool{"foo": true},
			content: `
// +build foo
// +build bar

package foo`,
			want: false,
		}, {
			desc:        "cgo tags satisfied",
			os:          "linux",
			genericTags: map[string]bool{"foo": true},
			content: `
// +build foo

package foo

/*
#cgo linux CFLAGS: -Ilinux
*/
import "C"
`,
			want: true,
		}, {
			desc: "cgo tags unsatisfied",
			os:   "linux",
			content: `
package foo

/*
#cgo !linux CFLAGS: -Inotlinux
*/
import "C"
`,
			want: false,
		}, {
			desc:    "release tags",
			content: "// +build go1.7,go1.8,go1.9,go1.91,go2.0\n\npackage foo",
			want:    true,
		}, {
			desc:    "release tag negated",
			content: "// +build !go1.8\n\npackage foo",
			want:    true,
		}, {
			desc:    "cgo tag",
			content: "// +build cgo",
			want:    true,
		}, {
			desc:    "cgo tag negated",
			content: "// +build !cgo",
			want:    true,
		}, {
			desc:    "race msan tags",
			content: "// +build msan race",
			want:    true,
		}, {
			desc:    "race msan tags negated",
			content: "//+ build !msan,!race",
			want:    true,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			c, _, _ := testConfig(t)
			gc := getGoConfig(c)
			gc.genericTags = tc.genericTags
			if gc.genericTags == nil {
				gc.genericTags = map[string]bool{"gc": true}
			}
			filename := tc.filename
			if filename == "" {
				filename = tc.desc + ".go"
			}
			content := []byte(tc.content)
			if len(content) == 0 {
				content = []byte(`package foo`)
			}

			path := filepath.Join(dir, filename)
			if err := os.WriteFile(path, content, 0o666); err != nil {
				t.Fatal(err)
			}

			fi := goFileInfo(path, "")
			var cgoTags *cgoTagsAndOpts
			if len(fi.copts) > 0 {
				cgoTags = fi.copts[0]
			}

			got := checkConstraints(c, tc.os, tc.arch, fi.goos, fi.goarch, fi.tags, cgoTags)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}
		})
	}
}

func TestIsOSArchSpecific(t *testing.T) {
	for _, tc := range []struct {
		desc              string
		filename, content string

		expectOSSpecific   bool
		expectArchSpecific bool
	}{
		{
			desc:               "normal",
			filename:           "foo.go",
			content:            "package foo",
			expectOSSpecific:   false,
			expectArchSpecific: false,
		},
		{
			desc:               "unix directive",
			filename:           "foo.go",
			content:            "//go:build unix\n\npackage foo",
			expectOSSpecific:   true,
			expectArchSpecific: false,
		},
		{
			desc:               "exclude-unix directive",
			filename:           "foo.go",
			content:            "//go:build !unix\n\npackage foo",
			expectOSSpecific:   true,
			expectArchSpecific: false,
		},
		{
			desc:               "arch directive",
			filename:           "foo.go",
			content:            "//go:build arm64\n\npackage foo",
			expectOSSpecific:   false,
			expectArchSpecific: true,
		},
		{
			desc:               "exclude-arch directive",
			filename:           "foo.go",
			content:            "//go:build !arm64\n\npackage foo",
			expectOSSpecific:   false,
			expectArchSpecific: true,
		},
		{
			desc:               "os directive",
			filename:           "foo.go",
			content:            "//go:build linux\n\npackage foo",
			expectOSSpecific:   true,
			expectArchSpecific: false,
		},
		{
			desc:               "exclude-os directive",
			filename:           "foo.go",
			content:            "//go:build !linux\n\npackage foo",
			expectOSSpecific:   true,
			expectArchSpecific: false,
		},
		{
			desc:               "os and arch directive",
			filename:           "foo.go",
			content:            "//go:build linux && amd64\n\npackage foo",
			expectOSSpecific:   true,
			expectArchSpecific: true,
		},
		{
			desc:               "unix and arch directive",
			filename:           "foo.go",
			content:            "//go:build unix && amd64\n\npackage foo",
			expectOSSpecific:   true,
			expectArchSpecific: true,
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			tmpDir, err := os.MkdirTemp(os.Getenv("TEST_TEMPDIR"), "TestIsOSSpecific_*")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				os.RemoveAll(tmpDir)
			})

			path := filepath.Join(tmpDir, tc.filename)
			if err := os.WriteFile(path, []byte(tc.content), 0o666); err != nil {
				t.Fatal(err)
			}
			fi := goFileInfo(path, "")
			var cgoTags *cgoTagsAndOpts
			if len(fi.copts) > 0 {
				cgoTags = fi.copts[0]
			}

			gotOSSpecific, gotArchSpecific := isOSArchSpecific(fi, cgoTags)
			if diff := cmp.Diff(tc.expectOSSpecific, gotOSSpecific); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}
			if diff := cmp.Diff(tc.expectArchSpecific, gotArchSpecific); diff != "" {
				t.Errorf("(-want, +got): %s", diff)
			}
		})
	}
}

func TestGoFileInfoLargeAndScannerEdgeCases(t *testing.T) {
	pad := string(bytes.Repeat([]byte("// padding comment line to exceed the initial 8KB read buffer\n"), 200))
	cases := []struct {
		name        string
		content     string
		wantPkg     string
		wantImports []string
		wantMain    bool
		wantEmbeds  []string
	}{
		{
			name:        "large_body_after_imports.go",
			content:     "package foo\n\nimport \"example.com/a\"\n\nfunc f() {}\n" + pad,
			wantPkg:     "foo",
			wantImports: []string{"example.com/a"},
		},
		{
			name:        "large_header_before_imports.go",
			content:     pad + "\npackage foo\n\nimport (\n\t\"example.com/a\"\n\t\"example.com/b\"\n)\n\nfunc f() {}\n",
			wantPkg:     "foo",
			wantImports: []string{"example.com/a", "example.com/b"},
		},
		{
			name:        "main_past_8kb.go",
			content:     "package main\n\nimport \"example.com/a\"\n\nfunc helper() {}\n" + pad + "\nfunc main() {}\n",
			wantPkg:     "main",
			wantImports: []string{"example.com/a"},
			wantMain:    true,
		},
		{
			name:     "main_with_receiver.go",
			content:  "package main\n\ntype T struct{}\nfunc (t *T) main() {}\n",
			wantPkg:  "main",
			wantMain: true,
		},
		{
			name:     "main_with_generic_receiver.go",
			content:  "package main\n\ntype T[A any] struct{}\nfunc (t *T[A]) main() {}\n",
			wantPkg:  "main",
			wantMain: true,
		},
		{
			name:     "main_after_bodyless_decl.go",
			content:  "package main\n\nfunc stub()\nfunc main() {}\n",
			wantPkg:  "main",
			wantMain: true,
		},
		{
			name:        "func_type_returning_main_pkg.go",
			content:     "package main\n\nimport main \"time\"\n\ntype Factory func() main.Time\ntype Alias = func() main.Time\nvar fn func() main.Time\nfunc helper() func() main.Time { return nil }\n",
			wantPkg:     "main",
			wantImports: []string{"time"},
			wantMain:    false,
		},
		{
			name:     "main_only_in_comment_and_string.go",
			content:  "package main\n\n// func main() {}\nvar s = `func main() {}`\nfunc helper() { _ = func() { /* func main() */ } }\n",
			wantPkg:  "main",
			wantMain: false,
		},
		{
			name:        "embed_past_8kb_and_raw_string.go",
			content:     "package foo\n\nimport _ \"embed\"\n\nvar fake = `\n//go:embed ignored.txt\n`\n" + pad + "\n//go:embed real.txt \"quoted dir/a.txt\"\nvar real []byte\n",
			wantPkg:     "foo",
			wantImports: []string{"embed"},
			wantEmbeds:  []string{"real.txt", "quoted dir/a.txt"},
		},
	}

	tmpDir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(tmpDir, tc.name)
			if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got := goFileInfo(p, "")
			if got.packageName != tc.wantPkg {
				t.Errorf("packageName = %q, want %q", got.packageName, tc.wantPkg)
			}
			if diff := cmp.Diff(tc.wantImports, got.imports); diff != "" {
				t.Errorf("imports (-want, +got): %s", diff)
			}
			if got.hasMainFunction != tc.wantMain {
				t.Errorf("hasMainFunction = %v, want %v", got.hasMainFunction, tc.wantMain)
			}
			var gotEmbeds []string
			for _, e := range got.embeds {
				gotEmbeds = append(gotEmbeds, e.path)
			}
			if diff := cmp.Diff(tc.wantEmbeds, gotEmbeds); diff != "" {
				t.Errorf("embeds (-want, +got): %s", diff)
			}
		})
	}
}

func FuzzGoHeaderMatchesParser(f *testing.F) {
	for _, source := range []string{
		"package p\n",
		"package func",
		"package A\nimport(;)",
		"package A\nimport alias\n\"example.com/p\"",
		"package A\nimport(`\xff`)",
		"package p; import \"example.com/p\"; var X int",
		"package p\nimport ( _ \"embed\"; alias `example.com/p`)\nfunc f() {}",
		"// comment\npackage p\nimport \"C\"\n",
		"package 日本語\nimport \"fmt\"\n",
		"package p\nimport \"invalid\n",
		"package p\nimport (\"x\"\n;\"y\")\n",
		"package p\n// \uFEFF\nimport \"x\"\n",
		"package p\nimport `x\uFEFF`\n",
		"\uFEFFpackage p\nimport \"x\"\n",
	} {
		f.Add(source)
	}
	f.Fuzz(func(t *testing.T, source string) {
		pkg, imports, _, _, ok := parseGoHeaderFast([]byte(source), false)
		if !ok {
			return
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), "test.go", source, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("fast parser accepted invalid header %q: %v", source, err)
		}
		if pkg != parsed.Name.Name {
			t.Fatalf("package = %q, want %q", pkg, parsed.Name.Name)
		}
		var want []string
		for _, imp := range parsed.Imports {
			value, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, value)
		}
		if diff := cmp.Diff(want, imports); diff != "" {
			t.Fatalf("imports (-want +got): %s", diff)
		}
	})
}

func TestFilterEmbedSubdirs(t *testing.T) {
	subdirs := []string{"cmd", "config", "prompts", "testdata"}
	if got := filterEmbedSubdirs(subdirs, []fileEmbed{{path: "schema.sql"}}); len(got) != 0 {
		t.Errorf("root-only file embed matched subdirs %v, want empty", got)
	}
	if got := filterEmbedSubdirs(subdirs, []fileEmbed{{path: "prompts/*.md"}}); len(got) != 1 || got[0] != "prompts" {
		t.Errorf("prompts/*.md matched %v, want [prompts]", got)
	}
	if got := filterEmbedSubdirs(subdirs, []fileEmbed{{path: "all:testdata"}}); len(got) != 1 || got[0] != "testdata" {
		t.Errorf("all:testdata matched %v, want [testdata]", got)
	}
	if got := filterEmbedSubdirs(subdirs, []fileEmbed{{path: "*"}}); len(got) != len(subdirs) {
		t.Errorf("* matched %v, want all %v", got, subdirs)
	}
}

func TestGoFileInfoBodyDiagnosticsAndPositions(t *testing.T) {
	dir := t.TempDir()
	malformed := filepath.Join(dir, "main.go")
	if err := os.WriteFile(malformed, []byte("package main\nfunc main("), 0o600); err != nil {
		t.Fatal(err)
	}
	info, logs := goFileInfoWithLogs(malformed, dir)
	if info.hasMainFunction || len(logs) == 0 {
		t.Fatalf("info = %+v, diagnostics = %v", info, logs)
	}
	source := "package p\nimport _ \"embed\"\n//line mapped.go:100\n//go:embed data\nvar data string\n"
	path := filepath.Join(dir, "embed.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	info, logs = goFileInfoWithLogs(path, dir)
	if len(logs) != 0 || len(info.embeds) != 1 {
		t.Fatalf("info = %+v, logs = %v", info, logs)
	}
	if info.embeds[0].pos.Line != 100 || !strings.HasSuffix(info.embeds[0].pos.Filename, "mapped.go") {
		t.Fatalf("position = %v", info.embeds[0].pos)
	}
}

func TestFilterEmbedSubdirsCharacterClasses(t *testing.T) {
	subdirs := []string{"a", "other"}
	for _, pattern := range []string{"a[^x]b", "a[/]b", "a[.-0]b"} {
		if got := filterEmbedSubdirs(subdirs, []fileEmbed{{path: pattern}}); len(got) != len(subdirs) {
			t.Errorf("%q pruned %v", pattern, got)
		}
	}
	if got := filterEmbedSubdirs(subdirs, []fileEmbed{{path: "a/[ab].txt"}}); len(got) != 1 || got[0] != "a" {
		t.Errorf("nested character class matched %v, want [a]", got)
	}
}

func TestGoFileInfoUnreadableDirectorySymlink(t *testing.T) {
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	alias := filepath.Join(dir, "alias.go")
	if err := os.Symlink(locked, alias); err != nil {
		t.Skip(err)
	}
	info, logs := goFileInfoWithLogs(alias, dir)
	if info.ext != unknownExt || len(logs) != 0 {
		t.Fatalf("info = %+v, logs = %v", info, logs)
	}
}

func BenchmarkGoFileInfoUnicodeBoundary(b *testing.B) {
	dir := b.TempDir()
	prefix := "package p\nfunc f() {}\n//"
	source := prefix + strings.Repeat("a", goFileInitialReadSize-1-len(prefix)) + "é" + strings.Repeat("b", 1<<20)
	path := filepath.Join(dir, "large.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		goFileInfoWithLogs(path, dir)
	}
}
