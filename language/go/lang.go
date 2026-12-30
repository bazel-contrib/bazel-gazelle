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

// Package golang provides support for Go and Go proto rules. It generates
// go_library, go_binary, go_test, and go_proto_library rules.
//
// # Configuration
//
// Go rules support the flags -build_tags, -go_prefix, and -external.
// They also support the directives # gazelle:build_tags, # gazelle:prefix,
// and # gazelle:importmap_prefix. See
// https://github.com/bazelbuild/bazel-gazelle/blob/master/README.rst#directives
// for information on these.
//
// # Rule generation
//
// Currently, Gazelle generates rules for one Go package per directory. In
// general, we aim to support Go code which is compatible with "go build". If
// there are no buildable packages, Gazelle will delete existing rules with
// default names. If there are multiple packages, Gazelle will pick one that
// matches the directory name or will print an error if no such package is
// found.
//
// Gazelle names library and test rules somewhat oddly: go_default_library, and
// go_default_test. This is for historic reasons: before the importpath
// attribute was mandatory, import paths were inferred from label names. Even if
// we never support multiple packages in the future (we should), we should
// migrate away from this because it's surprising. Libraries should generally
// be named after their directories.
//
// # Dependency resolution
//
// Go libraries are indexed by their importpath attribute. Gazelle attempts to
// resolve libraries by import path using the index, filtered using the
// vendoring algorithm. If an import doesn't match any known library, Gazelle
// guesses a name for it, locally (if the import path is under the current
// prefix), or in an external repository or vendor directory (depending
// on external mode).
//
// Gazelle has special cases for import paths associated with proto Well
// Known Types and Google APIs. rules_go declares canonical rules for these.
package golang

import (
	"context"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"github.com/bazel-contrib/bazel-gazelle/v2/resolve"
	languagev1 "github.com/bazelbuild/bazel-gazelle/language"
)

const goName = "go"

type goLang struct {
	repoConfigInputs repositoryConfigInputs

	// goPkgRels is a set of relative paths to directories containing buildable
	// Go code. If the value is false, it means the directory does not contain
	// buildable Go code, but it has a subdir which does.
	goPkgRels map[string]bool
}

// repositoryConfigInputs collects Go imports and internal visibility prefixes
// across goConfig clones.
type repositoryConfigInputs struct {
	mu     sync.Mutex
	output string
	used   map[string]bool
}

func (r *repositoryConfigInputs) record(importpath string) {
	if r != nil && r.output != "" {
		if importpath == "" {
			importpath = "*"
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.used[strings.TrimSuffix(importpath, "/")] = true
	}
}

func (gl *goLang) OnFinish(context.Context) error {
	r := &gl.repoConfigInputs
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.output == "" {
		return nil
	}
	return os.WriteFile(r.output, []byte(strings.Join(slices.Sorted(maps.Keys(r.used)), "\n")), 0o666)
}

var (
	_ language.Language       = (*goLang)(nil)
	_ config.Configurer       = (*goLang)(nil)
	_ compat.FlagConfigurer   = (*goLang)(nil)
	_ language.Generator      = (*goLang)(nil)
	_ language.Fixer          = (*goLang)(nil)
	_ resolve.Indexer         = (*goLang)(nil)
	_ resolve.Resolver        = (*goLang)(nil)
	_ languagev1.RepoUpdater  = (*goLang)(nil)
	_ languagev1.RepoImporter = (*goLang)(nil)
)

func (*goLang) Name() string { return goName }

func NewV2() language.Language {
	return &goLang{goPkgRels: make(map[string]bool)}
}
