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

package walk_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	"github.com/bazel-contrib/bazel-gazelle/v2/resolve"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	"github.com/bazel-contrib/bazel-gazelle/v2/testtools"
	"github.com/bazel-contrib/bazel-gazelle/v2/walk"
	"github.com/google/go-cmp/cmp"
)

func TestConfigureCallbackOrder(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{{Path: "a/b/"}})
	defer cleanup()

	check := func(t *testing.T, configureRels, callbackRels []string) {
		configureWant := []string{"", "a", "a/b"}
		if diff := cmp.Diff(configureWant, configureRels); diff != "" {
			t.Errorf("configure order (-want +got):\n%s", diff)
		}
		callbackWant := []string{"a/b", "a", ""}
		if diff := cmp.Diff(callbackWant, callbackRels); diff != "" {
			t.Errorf("callback order (-want +got):\n%s", diff)
		}
	}

	var configureRels, callbackRels []string
	c, cexts := testConfig(t, dir)
	cexts = append(cexts, &testConfigurer{func(_ *config.Config, rel string, _ *rule.File) {
		configureRels = append(configureRels, rel)
	}})
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		callbackRels = append(callbackRels, args.Rel)
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, configureRels, callbackRels)
}

func TestUpdateDirs(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{Path: "update/sub/"},
		{Path: "update/sub/sub/"},
		{
			Path:    "update/ignore/BUILD.bazel",
			Content: "# gazelle:ignore",
		},
		{Path: "update/ignore/sub/"},
		{
			Path:    "update/error/BUILD.bazel",
			Content: "(",
		},
		{Path: "update/error/sub/"},
	})
	defer cleanup()

	type visitSpec struct {
		Rel    string
		Update bool
	}
	for _, tc := range []struct {
		desc    string
		rels    []string
		mode    walk.Mode
		want    []visitSpec
		wantErr bool
	}{
		{
			desc: "visit_all_update_subdirs",
			rels: []string{"update"},
			mode: walk.VisitAllUpdateSubdirsMode,
			want: []visitSpec{
				{"update/error/sub", true},
				{"update/error", false},
				{"update/ignore/sub", true},
				{"update/ignore", false},
				{"update/sub/sub", true},
				{"update/sub", true},
				{"update", true},
				{"", false},
			},
			wantErr: true,
		}, {
			desc: "visit_all_update_dirs",
			rels: []string{"update", "update/ignore/sub"},
			mode: walk.VisitAllUpdateDirsMode,
			want: []visitSpec{
				{"update/error/sub", false},
				{"update/error", false},
				{"update/ignore/sub", true},
				{"update/ignore", false},
				{"update/sub/sub", false},
				{"update/sub", false},
				{"update", true},
				{"", false},
			},
			wantErr: true,
		}, {
			desc: "update_dirs",
			rels: []string{"update", "update/ignore/sub"},
			mode: walk.UpdateDirsMode,
			want: []visitSpec{
				{"update/ignore/sub", true},
				{"update/ignore", false},
				{"update", true},
				{"", false},
			},
		}, {
			desc: "update_subdirs",
			rels: []string{"update/ignore", "update/sub"},
			mode: walk.UpdateSubdirsMode,
			want: []visitSpec{
				{"update/ignore/sub", true},
				{"update/ignore", false},
				{"update/sub/sub", true},
				{"update/sub", true},
				{"update", false},
				{"", false},
			},
		},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			c, cexts := testConfig(t, dir)
			dirs := make([]string, len(tc.rels))
			for i, rel := range tc.rels {
				dirs[i] = filepath.Join(dir, filepath.FromSlash(rel))
			}

			var visits []visitSpec
			err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), dirs, tc.mode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
				visits = append(visits, visitSpec{args.Rel, args.Update})
				return walk.WalkFuncResult{}, nil
			})
			if tc.wantErr && err == nil {
				t.Fatal("unexpected success")
			}
			if !tc.wantErr {
				if err != nil {
					t.Fatal(err)
				}
				if diff := cmp.Diff(tc.want, visits); diff != "" {
					t.Errorf("Walk visits (-want +got):\n%s", diff)
				}
			}
		})
	}
}

func TestGenMode(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{Path: "mode-create/"},
		{Path: "mode-create/a.go"},
		{Path: "mode-create/sub/"},
		{Path: "mode-create/sub/b.go"},
		{Path: "mode-create/sub/sub2/"},
		{Path: "mode-create/sub/sub2/sub3/c.go"},
		{Path: "mode-update/"},
		{
			Path:    "mode-update/BUILD.bazel",
			Content: "# gazelle:generation_mode update_only",
		},
		{Path: "mode-update/a.go"},
		{Path: "mode-update/sub/"},
		{Path: "mode-update/sub/b.go"},
		{Path: "mode-update/sub/sub2/"},
		{Path: "mode-update/sub/sub2/sub3/c.go"},
		{Path: "mode-update/sub/sub3/"},
		{Path: "mode-update/sub/sub3/BUILD.bazel"},
		{Path: "mode-update/sub/sub3/d.go"},
		{Path: "mode-update/sub/sub3/sub4/"},
		{Path: "mode-update/sub/sub3/sub4/e.go"},
	})
	defer cleanup()

	type visitSpec struct {
		rel            string
		subdirs, files []string
	}

	check := func(t *testing.T, visits []visitSpec) {
		t.Helper()
		if len(visits) != 7 {
			t.Errorf("Expected 7 visits, got %v", len(visits))
		}

		if !reflect.DeepEqual(visits[len(visits)-1].subdirs, []string{"mode-create", "mode-update"}) {
			t.Errorf("Last visit should be root dir with 2 subdirs")
		}

		if len(visits[0].subdirs) != 0 || len(visits[0].files) != 1 || visits[0].files[0] != "c.go" {
			t.Errorf("Leaf visit should be only files: %v", visits[0])
		}
		modeUpdateFiles1 := []string{"BUILD.bazel", "d.go", "sub4/e.go"}
		if !reflect.DeepEqual(visits[4].files, modeUpdateFiles1) {
			t.Errorf("update mode should contain files in subdirs. Want %v, got: %v", modeUpdateFiles1, visits[5].files)
		}

		modeUpdateFiles2 := []string{"BUILD.bazel", "a.go", "sub/b.go", "sub/sub2/sub3/c.go"}
		if !reflect.DeepEqual(visits[5].files, modeUpdateFiles2) {
			t.Errorf("update mode should contain files in subdirs. Want %v, got: %v", modeUpdateFiles2, visits[5].files)
		}

		// Verify every file+directory is only passed to a single WalkFunc invocation.
		filesSeen := make(map[string]string)
		for _, v := range visits {
			for _, f := range v.files {
				fullPath := filepath.Join(v.rel, f)
				if p, exists := filesSeen[fullPath]; exists {
					t.Errorf("File %q already seen in %q, now also in %q", fullPath, p, v.rel)
				}
				filesSeen[fullPath] = v.rel
			}
			for _, f := range v.subdirs {
				fullPath := filepath.Join(v.rel, f)
				if p, exists := filesSeen[fullPath]; exists {
					t.Errorf("Dir %q already seen in %q, now also in %q", fullPath, p, v.rel)
				}
				filesSeen[fullPath] = v.rel
			}
		}
	}

	c, cexts := testConfig(t, dir)
	var visits []visitSpec
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		visits = append(visits, visitSpec{
			rel:     args.Rel,
			subdirs: args.Subdirs,
			files:   args.RegularFiles,
		})
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, visits)
}

func TestCustomBuildName(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path:    "BUILD.bazel",
			Content: "# gazelle:build_file_name BUILD.test",
		}, {
			Path: "BUILD",
		}, {
			Path: "sub/BUILD.test",
		}, {
			Path: "sub/BUILD.bazel",
		},
	})
	defer cleanup()

	check := func(t *testing.T, rels []string) {
		t.Helper()
		want := []string{
			"sub/BUILD.test",
			"BUILD.bazel",
		}
		if diff := cmp.Diff(want, rels); diff != "" {
			t.Errorf("Walk relative paths (-want +got):\n%s", diff)
		}
	}

	c, cexts := testConfig(t, dir)
	var rels []string
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		rel, err := filepath.Rel(c.RepoRoot, args.File.Path)
		if err != nil {
			t.Error(err)
		} else {
			rels = append(rels, filepath.ToSlash(rel))
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, rels)
}

func TestExcludeFiles(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `
# gazelle:exclude **/*.pb.go
# gazelle:exclude *.gen.go
# gazelle:exclude a.go
# gazelle:exclude c/**/b
# gazelle:exclude gen
# gazelle:exclude ign
# gazelle:exclude sub/b.go
# gazelle:exclude vendir
# gazelle:exclude escaped\.go
# gazelle:exclude {left,right}.tmp
# gazelle:exclude caffè.txt

gen(
    name = "x",
    out = "gen",
)`,
		},
		{
			Path: ".bazelignore",
			Content: `
dir
dir2/a/b
dir3/

# Globs are not allowed in .bazelignore so this will not be ignored
foo/*

# Random comment followed by a line
a.file

# Paths can have a ./ prefix
./b.file
././blah/../ugly/c.file
`,
		},
		{Path: ".dot"},       // not ignored
		{Path: "_blank"},     // not ignored
		{Path: "a/a.proto"},  // not ignored
		{Path: "a/b.gen.go"}, // not ignored
		{Path: "dir2/a/c"},   // not ignored
		{Path: "foo/a/c"},    // not ignored
		{Path: "caffe.txt"},  // not ignored
		{Path: "center.tmp"}, // not ignored

		{Path: "a.gen.go"},            // ignored by '*.gen.go'
		{Path: "a.go"},                // ignored by 'a.go'
		{Path: "a.pb.go"},             // ignored by '**/*.pb.go'
		{Path: "a/a.pb.go"},           // ignored by '**/*.pb.go'
		{Path: "a/b/a.pb.go"},         // ignored by '**/*.pb.go'
		{Path: "c/x/b/foo"},           // ignored by 'c/**/b'
		{Path: "c/x/y/b/bar"},         // ignored by 'c/**/b'
		{Path: "c/x/y/b/foo/bar"},     // ignored by 'c/**/b'
		{Path: "ign/bad"},             // ignored by 'ign'
		{Path: "sub/b.go"},            // ignored by 'sub/b.go'
		{Path: "vendir/contents.txt"}, // ignored by 'vendir'
		{Path: "escaped.go"},          // ignored by 'escaped\.go'
		{Path: "left.tmp"},            // ignored by '{left,right}.tmp'
		{Path: "right.tmp"},           // ignored by '{left,right}.tmp'
		{Path: "caffè.txt"},           // ignored by 'caffè.txt'
		{Path: "dir/contents"},        // ignored by .bazelignore 'dir'
		{Path: "dir2/a/b"},            // ignored by .bazelignore 'dir2/a/b'
		{Path: "dir3/g/h"},            // ignored by .bazelignore 'dir3/'
		{Path: "a.file"},              // ignored by .bazelignore 'a.file'
		{Path: "b.file"},              // ignored by .bazelignore './b.file'
		{Path: "ugly/c.file"},         // ignored by .bazelignore '././blah/../ugly/c.file'
	})
	defer cleanup()

	check := func(t *testing.T, files []string) {
		t.Helper()
		want := []string{"a/a.proto", "a/b.gen.go", "dir2/a/c", "foo/a/c", ".bazelignore", ".dot", "BUILD.bazel", "_blank", "caffe.txt", "center.tmp"}
		if diff := cmp.Diff(want, files); diff != "" {
			t.Errorf("Walk files (-want +got):\n%s", diff)
		}
	}

	c, cexts := testConfig(t, dir)
	var files []string
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		for _, f := range args.RegularFiles {
			files = append(files, path.Join(args.Rel, f))
		}
		for _, f := range args.GenFiles {
			files = append(files, path.Join(args.Rel, f))
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, files)
}

func TestExcludeSelf(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
		}, {
			Path:    "sub/BUILD.bazel",
			Content: "# gazelle:exclude .",
		}, {
			Path: "sub/below/BUILD.bazel",
		},
	})
	defer cleanup()

	check := func(t *testing.T, rels []string) {
		t.Helper()
		want := []string{""}
		if diff := cmp.Diff(want, rels); diff != "" {
			t.Errorf("Walk relative paths (-want +got):\n%s", diff)
		}
	}

	c, cexts := testConfig(t, dir)
	var rels []string
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateDirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		rels = append(rels, args.Rel)
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, rels)
}

func TestExcludeRelativeAncestor(t *testing.T) {
	// Exclude values are joined with the directory that declares them and
	// cleaned, so a value that points towards an ancestor with ".." must
	// exclude the path it resolves to, and nested (multi-segment) patterns
	// must match the full relative path.
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path:    "BUILD.bazel",
			Content: "# gazelle:exclude deep/nested/file",
		},
		{
			Path:    "sub/BUILD.bazel",
			Content: "# gazelle:exclude ../sub/child",
		},
		{Path: "sub/child/x"},       // excluded by '../sub/child' in sub
		{Path: "sub/kept/x"},        // not excluded
		{Path: "deep/nested/file"},  // excluded by 'deep/nested/file'
		{Path: "deep/nested/other"}, // not excluded
	})
	defer cleanup()

	var rels, files []string
	c, cexts := testConfig(t, dir)
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		rels = append(rels, args.Rel)
		for _, f := range args.RegularFiles {
			files = append(files, path.Join(args.Rel, f))
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	wantRels := []string{"deep/nested", "deep", "sub/kept", "sub", ""}
	if diff := cmp.Diff(wantRels, rels); diff != "" {
		t.Errorf("Walk relative paths (-want +got):\n%s", diff)
	}
	wantFiles := []string{"deep/nested/other", "sub/kept/x", "sub/BUILD.bazel", "BUILD.bazel"}
	if diff := cmp.Diff(wantFiles, files); diff != "" {
		t.Errorf("Walk files (-want +got):\n%s", diff)
	}
}

func TestExcludeSiblingIndependence(t *testing.T) {
	// Exclude patterns added in one directory's configuration must not
	// affect the configuration inherited by a sibling directory. Literals
	// are copied on write and globs are appended to the clone's own slice.
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `
# gazelle:exclude shared.txt
# gazelle:exclude *.root-gen
`,
		},
		{
			Path: "a/BUILD.bazel",
			Content: `
# gazelle:exclude a-only.txt
# gazelle:exclude *.a-gen
`,
		},
		{
			Path: "b/BUILD.bazel",
			Content: `
# gazelle:exclude b-only.txt
# gazelle:exclude *.b-gen
`,
		},
		{Path: "shared.txt"},   // excluded by root
		{Path: "cli.txt"},      // excluded by -exclude
		{Path: "x.root-gen"},   // excluded by root's glob
		{Path: "kept.txt"},     // not excluded
		{Path: "a/a-only.txt"}, // excluded in a
		{Path: "a/x.a-gen"},    // excluded in a
		{Path: "a/b-only.txt"}, // not excluded: a does not inherit b's exclude
		{Path: "a/y.b-gen"},    // not excluded in a
		{Path: "a/kept.txt"},   // not excluded
		{Path: "b/b-only.txt"}, // excluded in b
		{Path: "b/y.b-gen"},    // excluded in b
		{Path: "b/a-only.txt"}, // not excluded: b does not inherit a's exclude
		{Path: "b/x.a-gen"},    // not excluded in b
		{Path: "b/kept.txt"},   // not excluded
	})
	defer cleanup()

	cexts := []config.Configurer{&config.CommonConfigurer{}, &walk.Configurer{}, &resolve.Configurer{}}
	c := testtools.NewTestConfig(t, cexts, nil, []string{"-repo_root", dir, "-exclude", "cli.txt"})
	var files []string
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		for _, f := range args.RegularFiles {
			files = append(files, path.Join(args.Rel, f))
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"a/BUILD.bazel", "a/b-only.txt", "a/kept.txt", "a/y.b-gen",
		"b/BUILD.bazel", "b/a-only.txt", "b/kept.txt", "b/x.a-gen",
		"BUILD.bazel", "kept.txt",
	}
	if diff := cmp.Diff(want, files); diff != "" {
		t.Errorf("Walk files (-want +got):\n%s", diff)
	}
}

func TestGeneratedFiles(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `
unknown_rule(
    name = "blah1",
    out = "gen1",
)

unknown_rule(
    name = "blah2",
    outs = [
        "gen2",
        "gen-and-static",
    ],
)
`,
		},
		{Path: "gen-and-static"},
		{Path: "static"},
	})
	defer cleanup()

	check := func(t *testing.T, regularFiles, genFiles []string) {
		t.Helper()
		regWant := []string{"BUILD.bazel", "gen-and-static", "static"}
		if diff := cmp.Diff(regWant, regularFiles); diff != "" {
			t.Errorf("Walk regularFiles (-want +got):\n%s", diff)
		}
		genWant := []string{"gen1", "gen2", "gen-and-static"}
		if diff := cmp.Diff(genWant, genFiles); diff != "" {
			t.Errorf("Walk genFiles (-want +got):\n%s", diff)
		}
	}

	c, cexts := testConfig(t, dir)
	var regularFiles, genFiles []string
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		for _, f := range args.RegularFiles {
			regularFiles = append(regularFiles, path.Join(args.Rel, f))
		}
		for _, f := range args.GenFiles {
			genFiles = append(genFiles, path.Join(args.Rel, f))
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, regularFiles, genFiles)
}

func TestFollow(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `
# gazelle:follow a
# gazelle:exclude _*
`,
		},
		{Path: "_a/"},
		{Path: "_b/"},
		{Path: "_c"},
		{
			Path:    "a",
			Symlink: "_a",
		},
		{
			Path:    "b",
			Symlink: "_b",
		},
		{
			Path:    "c",
			Symlink: "_c",
		},
	})
	defer cleanup()

	check := func(t *testing.T, regularFiles, subdirs []string) {
		t.Helper()
		wantRegularFiles := []string{"BUILD.bazel", "b", "c"}
		if diff := cmp.Diff(wantRegularFiles, regularFiles); diff != "" {
			t.Errorf("regular files (-want, +got):\n%s", diff)
		}
		wantSubdirs := []string{"a"}
		if diff := cmp.Diff(wantSubdirs, subdirs); diff != "" {
			t.Errorf("subdirs (-want, +got):\n%s", diff)
		}
	}

	c, cexts := testConfig(t, dir)
	var gotRegularFiles, gotSubdirs []string
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.UpdateDirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		gotRegularFiles = args.RegularFiles
		gotSubdirs = args.Subdirs
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, gotRegularFiles, gotSubdirs)
}

func TestSubdirsContained(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `
# gazelle:exclude exclude
# gazelle:generation_mode update_only
`,
		},
		{
			Path: "with_build_file/BUILD.bazel",
		},
		{
			Path: "with_build_file/sub/file.txt",
		},
		{
			Path: "without_build_file/file.txt",
		},
		{
			Path: "without_build_file/sub/file.txt",
		},
		{
			Path: "exclude/file.txt",
		},
		{
			Path: "exclude/sub/file.txt",
		},
	})
	defer cleanup()

	wantRegularFiles := []string{"BUILD.bazel", "without_build_file/file.txt", "without_build_file/sub/file.txt"}
	wantSubdirs := []string{"with_build_file", "without_build_file", "without_build_file/sub"}
	check := func(t *testing.T, regularFiles, subdirs []string) {
		if diff := cmp.Diff(wantRegularFiles, regularFiles); diff != "" {
			t.Errorf("regular files (-want, +got):\n%s", diff)
		}
		if diff := cmp.Diff(wantSubdirs, subdirs); diff != "" {
			t.Errorf("subdirs (-want, +got):\n%s", diff)
		}
	}

	c, cexts := testConfig(t, dir)
	var rootRegularFiles, rootSubdirs []string
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateDirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		if args.Rel == "" {
			rootRegularFiles = args.RegularFiles
			rootSubdirs = args.Subdirs
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, rootRegularFiles, rootSubdirs)
}

func TestRelsToVisit(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{Path: "update/sub/"},
		{Path: "extra/a/sub/"},
		{Path: "extra/b/sub/"},
		{Path: "extra/does/not/"},
	})
	defer cleanup()

	// Update the update/ directory only without recursing.
	// Return extra/a/ through RelsToVisit.
	var configuredRels, visitedRels, updatedRels []string
	c, cexts := testConfig(t, dir)
	cexts = append(cexts, &testConfigurer{
		configure: func(_ *config.Config, rel string, _ *rule.File) {
			configuredRels = append(configuredRels, rel)
		},
	})
	updateDir := filepath.Join(dir, "update")
	cache := walk.NewCache(c)
	err := walk.Walk(t.Context(), c, cexts, cache, []string{updateDir}, walk.UpdateDirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		visitedRels = append(visitedRels, args.Rel)
		if args.Update {
			updatedRels = append(updatedRels, args.Rel)
		}
		res := walk.WalkFuncResult{}
		switch args.Rel {
		case "update":
			res.RelsToVisit = []string{"update", "extra/a"}
		case "extra/a":
			res.RelsToVisit = []string{"update", "extra/b/sub"}
		case "extra/b/sub":
			res.RelsToVisit = []string{"update", "extra/b"}
		case "extra/b":
			res.RelsToVisit = []string{"extra/does/not/exist"}
		}
		return res, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify directories mentioned in RelsToVisit were configured, as well as
	// their parents.
	wantConfiguredRels := []string{"", "update", "extra", "extra/a", "extra/b", "extra/b/sub", "extra/does", "extra/does/not"}
	if diff := cmp.Diff(wantConfiguredRels, configuredRels); diff != "" {
		t.Errorf("configured rels (-want,+got):\n%s", diff)
	}
	// Verify directories mentioned in RelsToVisit were visited, as well as their
	// parents.
	wantVisitedRels := []string{"update", "", "extra", "extra/a", "extra/b", "extra/b/sub", "extra/does", "extra/does/not"}
	if diff := cmp.Diff(wantVisitedRels, visitedRels); diff != "" {
		t.Errorf("visited rels (-want,+got)\n%s", diff)
	}
	// Verify directories mentioned in RelsToVisit were not updated.
	wantUpdatedRels := []string{"update"}
	if diff := cmp.Diff(wantUpdatedRels, updatedRels); diff != "" {
		t.Errorf("updated rels (-want,+got)\n%s", diff)
	}
}

func TestGetDirInfo(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `
# gazelle:exclude exclude
genrule(
    name = "gen",
		outs = ["gen.txt"],
)
`,
		},
		{
			Path: "exclude",
		},
		{
			Path: "file",
		},
		{
			Path: "subdir/",
		},
	})
	defer cleanup()

	wantRegularFiles := []string{"BUILD.bazel", "file"}
	wantSubdirs := []string{"subdir"}
	wantGenFiles := []string{"gen.txt"}

	c, cexts := testConfig(t, dir)
	cache := walk.NewCache(c)
	err := walk.Walk(t.Context(), c, cexts, cache, []string{dir}, walk.VisitAllUpdateDirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		di, err := cache.GetDirInfo("")
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(wantRegularFiles, di.RegularFiles); diff != "" {
			t.Errorf("regular files (-want, +got):\n%s", diff)
		}
		if diff := cmp.Diff(wantSubdirs, di.Subdirs); diff != "" {
			t.Errorf("subdirectories (-want, +got):\n%s", diff)
		}
		if diff := cmp.Diff(wantGenFiles, di.GenFiles); diff != "" {
			t.Errorf("gen files (-want, +got):\n%s", diff)
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGetDirInfoSubdir(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path:    "BUILD.bazel",
			Content: `# gazelle:exclude x`,
		},
		{
			Path: "a/b/c.txt",
		},
		{
			Path: "x/y/z.txt",
		},
	})
	defer cleanup()

	c, cexts := testConfig(t, dir)
	cache := walk.NewCache(c)
	err := walk.Walk(t.Context(), c, cexts, cache, []string{dir}, walk.UpdateDirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		bInfo, err := cache.GetDirInfo("a/b")
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff([]string{"c.txt"}, bInfo.RegularFiles); diff != "" {
			t.Errorf("a/b: regular files (-want, +got):\n%s", diff)
		}

		if _, err := cache.GetDirInfo("x/y"); err == nil {
			t.Errorf("x/y: unexpected success")
		}
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGetDirInfoErrorOnParent(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path:    "BUILD.bazel",
			Content: `filegroup(name = "foo". srcs = ["parent/child/file.txt"])`,
		},
		{
			Path: "parent/child/file.txt",
		},
	})
	defer cleanup()

	c, cexts := testConfig(t, dir)
	cache := walk.NewCache(c)
	err := walk.Walk(t.Context(), c, cexts, cache, []string{dir}, walk.UpdateDirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		di, err := cache.GetDirInfo("parent/child")
		if err == nil {
			t.Error("expected error due to error in parent")
		}

		// Verify that the returned DirInfo when an error was returned
		if di.File != nil || len(di.RegularFiles) != 0 || len(di.Subdirs) != 0 || len(di.GenFiles) != 0 {
			t.Errorf("expected empty DirInfo when parent is excluded, got RegularFiles=%v, Subdirs=%v, GenFiles=%v",
				di.RegularFiles, di.Subdirs, di.GenFiles)
		}

		return walk.WalkFuncResult{}, nil
	})
	if err == nil {
		t.Error("expected error due to error in parent")
	}
}

func testConfig(t *testing.T, dir string) (*config.Config, []config.Configurer) {
	args := []string{"-repo_root", dir}
	cexts := []config.Configurer{&config.CommonConfigurer{}, &walk.Configurer{}, &resolve.Configurer{}}
	c := testtools.NewTestConfig(t, cexts, nil, args)
	return c, cexts
}

var _ config.Configurer = (*testConfigurer)(nil)

type testConfigurer struct {
	configure func(c *config.Config, rel string, f *rule.File)
}

func (*testConfigurer) KnownDirectives() []string { return nil }

func (tc *testConfigurer) Configure(_ context.Context, args config.ConfigureArgs) error {
	tc.configure(args.Config, args.Rel, args.File)
	return nil
}

func TestDirectiveFile(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `# gazelle:directive_file directives.cfg
# gazelle:exclude inline_excluded
`,
		},
		{
			Path: "directives.cfg",
			Content: `# gazelle:exclude external_excluded
`,
		},
		{Path: "kept/"},
		{Path: "inline_excluded/"},
		{Path: "external_excluded/"},
	})
	defer cleanup()

	// Walk and collect visited rels. Both inline_excluded and
	// external_excluded should be excluded.
	var visited []string
	c, cexts := testConfig(t, dir)
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		visited = append(visited, args.Rel)
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"kept", ""}
	if diff := cmp.Diff(want, visited); diff != "" {
		t.Errorf("visited directories (-want +got):\n%s", diff)
	}
}

func TestDirectiveFileWithResolve(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `# gazelle:directive_file resolve_overrides.cfg
`,
		},
		{
			Path: "resolve_overrides.cfg",
			Content: `# gazelle:resolve go example.com/foo //third_party:foo
# gazelle:resolve go example.com/bar //third_party:bar
`,
		},
	})
	defer cleanup()

	// Walk and verify that the resolve directives from the external file
	// are visible in the file's directives.
	var gotDirectives []rule.Directive
	c, cexts := testConfig(t, dir)
	cexts = append(cexts, &testConfigurer{func(_ *config.Config, rel string, f *rule.File) {
		if rel == "" && f != nil {
			gotDirectives = f.Directives
		}
	}})
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []rule.Directive{
		{Key: "resolve", Value: "go example.com/foo //third_party:foo"},
		{Key: "resolve", Value: "go example.com/bar //third_party:bar"},
	}
	if diff := cmp.Diff(want, gotDirectives); diff != "" {
		t.Errorf("directives (-want +got):\n%s", diff)
	}
}

func TestDirectiveFileOrdering(t *testing.T) {
	// Directives from the external file should appear at the position of
	// the directive_file entry. Inline directives after it take precedence
	// for last-writer-wins semantics.
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `# gazelle:resolve go example.com/before //before
# gazelle:directive_file overrides.cfg
# gazelle:resolve go example.com/after //after
`,
		},
		{
			Path: "overrides.cfg",
			Content: `# gazelle:resolve go example.com/external //external
`,
		},
	})
	defer cleanup()

	var gotDirectives []rule.Directive
	c, cexts := testConfig(t, dir)
	cexts = append(cexts, &testConfigurer{func(_ *config.Config, rel string, f *rule.File) {
		if rel == "" && f != nil {
			gotDirectives = f.Directives
		}
	}})
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []rule.Directive{
		{Key: "resolve", Value: "go example.com/before //before"},
		{Key: "resolve", Value: "go example.com/external //external"},
		{Key: "resolve", Value: "go example.com/after //after"},
	}
	if diff := cmp.Diff(want, gotDirectives); diff != "" {
		t.Errorf("directives (-want +got):\n%s", diff)
	}
}

func TestDirectiveFileNoRecursion(t *testing.T) {
	// directive_file entries inside an external file should produce an error
	// and be skipped.
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{
			Path: "BUILD.bazel",
			Content: `# gazelle:directive_file level1.cfg
`,
		},
		{
			Path: "level1.cfg",
			Content: `# gazelle:resolve go example.com/foo //foo
# gazelle:directive_file level2.cfg
`,
		},
		{
			Path: "level2.cfg",
			Content: `# gazelle:resolve go example.com/bar //bar
`,
		},
	})
	defer cleanup()

	var gotDirectives []rule.Directive
	c, cexts := testConfig(t, dir)
	cexts = append(cexts, &testConfigurer{func(_ *config.Config, rel string, f *rule.File) {
		if rel == "" && f != nil {
			gotDirectives = f.Directives
		}
	}})
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		return walk.WalkFuncResult{}, nil
	})

	// Walk should return an error about recursive directive_file.
	if err == nil {
		t.Fatal("expected error for recursive directive_file, got nil")
	}
	if !strings.Contains(err.Error(), "recursive directive_file is not supported") {
		t.Errorf("expected error about recursive directive_file, got: %v", err)
	}

	// Only the resolve from level1.cfg should be present; the recursive
	// directive_file entry is skipped.
	want := []rule.Directive{
		{Key: "resolve", Value: "go example.com/foo //foo"},
	}
	if diff := cmp.Diff(want, gotDirectives); diff != "" {
		t.Errorf("directives (-want +got):\n%s", diff)
	}
}

func TestDirectiveFileRelativeToPackage(t *testing.T) {
	// directive_file paths should be resolved relative to the directory
	// containing the BUILD file, not the repo root.
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{Path: "BUILD.bazel", Content: ""},
		{
			Path: "sub/BUILD.bazel",
			Content: `# gazelle:directive_file local_directives.cfg
`,
		},
		{
			Path: "sub/local_directives.cfg",
			Content: `# gazelle:resolve go example.com/sub //sub:lib
`,
		},
		{Path: "sub/child/"},
	})
	defer cleanup()

	var gotDirectives []rule.Directive
	c, cexts := testConfig(t, dir)
	cexts = append(cexts, &testConfigurer{func(_ *config.Config, rel string, f *rule.File) {
		if rel == "sub" && f != nil {
			gotDirectives = f.Directives
		}
	}})
	err := walk.Walk(t.Context(), c, cexts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		return walk.WalkFuncResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []rule.Directive{
		{Key: "resolve", Value: "go example.com/sub //sub:lib"},
	}
	if diff := cmp.Diff(want, gotDirectives); diff != "" {
		t.Errorf("directives (-want +got):\n%s", diff)
	}
}

func TestWalkCanceledBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	dir := t.TempDir()
	c, cexts := testConfig(t, dir)
	cache := walk.NewCache(c)
	wf := func(walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		t.Fatal("wf called unexpectedly")
		return walk.WalkFuncResult{}, nil
	}
	err := walk.Walk(ctx, c, cexts, cache, []string{dir}, walk.VisitAllUpdateSubdirsMode, wf)
	if !errors.Is(err, ctx.Err()) {
		t.Fatalf("Walk unexpected error: got %v, want %v", err, ctx.Err())
	}
}

func TestWalkCanceledAfterStart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	dir := t.TempDir()
	for _, name := range []string{"0_ok", "1_do_not_visit"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0777); err != nil {
			t.Fatal(err)
		}
	}

	visitedC := make(chan string)
	c, cexts := testConfig(t, dir)
	cache := walk.NewCache(c)
	wf := func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		visitedC <- args.Rel
		<-ctx.Done()
		return walk.WalkFuncResult{}, nil
	}
	go func() {
		defer close(visitedC)
		err := walk.Walk(ctx, c, cexts, cache, []string{dir}, walk.VisitAllUpdateSubdirsMode, wf)
		if !errors.Is(err, ctx.Err()) {
			t.Fatalf("Walk unexpected error: got %v, want %v", err, ctx.Err())
		}
	}()

	got := <-visitedC
	if got != "0_ok" {
		t.Fatalf(`visiting root directory: got %q, want "0_ok"`, got)
	}
	cancel()
	got, ok := <-visitedC
	if ok {
		t.Fatalf("subdirectory visited after cancellation: %q", got)
	}
}

// BenchmarkWalk measures how long it takes Walk to traverse a synthetic repo.
//
// There are 10 top-level directories. Each has 10 subdirectories. Each of
// those has 10 subdirectories (so 1001 directories in total).
//
// Each directory has 10 files and a BUILD file with a filegroup that includes
// those files (the content isn't really important, we just want to exercise
// the parser a little bit.)
//
// This is somewhat unrealistic: the whole tree is likely to be in the kernel's
// memory in the kernel's file cache, so this doesn't measure I/O to disk.
// Still, this is frequently true for real projects where Gazelle is invoked.
func BenchmarkWalk(b *testing.B) {
	// Create a fake repo to walk.
	subdirCount := 10
	fileCount := 10
	levelCount := 3

	buildFileBuilder := &bytes.Buffer{}
	fmt.Fprintf(buildFileBuilder, "filegroup(\n    srcs = [\n")
	for i := range fileCount {
		fmt.Fprintf(buildFileBuilder, "        \"f%d\",\n", i)
	}
	fmt.Fprintf(buildFileBuilder, "    ],\n)\n")
	buildFileContent := buildFileBuilder.Bytes()

	rootDir := b.TempDir()
	var createDir func(string, int)
	createDir = func(dir string, level int) {
		buildFilePath := filepath.Join(dir, "BUILD")
		if err := os.WriteFile(buildFilePath, buildFileContent, 0666); err != nil {
			b.Fatal(err)
		}

		for i := range fileCount {
			filePath := filepath.Join(dir, fmt.Sprintf("f%d", i))
			if err := os.WriteFile(filePath, nil, 0666); err != nil {
				b.Fatal(err)
			}
		}

		if level < levelCount {
			for i := range subdirCount {
				subdir := filepath.Join(dir, fmt.Sprintf("d%d", i))
				if err := os.Mkdir(subdir, 0777); err != nil {
					b.Fatal(err)
				}
				createDir(subdir, level+1)
			}
		}
	}
	createDir(rootDir, 0)

	cexts := []config.Configurer{&walk.Configurer{}}
	c := config.New()
	c.RepoRoot = rootDir
	c.RepoRoot = rootDir
	c.IndexLibraries = true
	fs := flag.NewFlagSet("gazelle", flag.ContinueOnError)
	for _, cext := range cexts {
		cext.(*walk.Configurer).RegisterFlags(fs, "update", c)
	}
	args := []string{rootDir}
	if err := fs.Parse(args); err != nil {
		b.Fatal(err)
	}
	for _, cext := range cexts {
		cext.(*walk.Configurer).CheckFlags(fs, c)
	}

	// Benchmark calling Walk with a trivial callback function.
	wf := func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		return walk.WalkFuncResult{}, nil
	}
	cache := walk.NewCache(c)

	for b.Loop() {
		if err := walk.Walk(b.Context(), c, nil, cache, fs.Args(), walk.VisitAllUpdateSubdirsMode, wf); err != nil {
			b.Fatal(err)
		}
	}
}

func TestGetDirInfoMalformedBuildIsConsistent(t *testing.T) {
	dir, cleanup := testtools.CreateFiles(t, []testtools.FileSpec{
		{Path: "p/BUILD.bazel", Content: "filegroup("},
		{Path: "p/kept.go", Content: "package p"},
	})
	defer cleanup()
	c, _ := testConfig(t, dir)
	cache := walk.NewCache(c)
	for i := 0; i < 2; i++ {
		info, err := cache.GetDirInfo("p")
		if err == nil {
			t.Fatal("expected parse error")
		}
		if len(info.RegularFiles) != 0 {
			t.Fatalf("call %d returned %v", i, info.RegularFiles)
		}
	}
}

func TestWalkLargeDirectory(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 1100; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%04d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := testConfig(t, dir)
	info, err := walk.NewCache(c).GetDirInfo("")
	if err != nil {
		t.Fatal(err)
	}
	if len(info.RegularFiles) != 1100 {
		t.Fatalf("got %d files", len(info.RegularFiles))
	}
	for i, name := range info.RegularFiles {
		if name != fmt.Sprintf("f%04d", i) {
			t.Fatalf("entry %d = %s", i, name)
		}
	}
}
