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

package merger

import (
	"fmt"
	"strings"

	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	bzl "github.com/bazel-contrib/buildtools/v10/build"
)

// LoadFixer updates load statements using a fixed set of known loads.
// A LoadFixer may be reused for multiple files.
type LoadFixer struct {
	knownLoads   []knownLoad
	knownFiles   map[string]struct{}
	knownSymbols map[string]string
}

type knownLoad struct {
	name  string
	after []string
}

// NewLoadFixer returns a LoadFixer for knownLoads. Changes to knownLoads after
// this function returns do not affect the fixer.
func NewLoadFixer(knownLoads []rule.LoadInfo) *LoadFixer {
	symbolCount := 0
	for _, l := range knownLoads {
		symbolCount += len(l.Symbols)
	}

	fixer := &LoadFixer{
		knownLoads:   make([]knownLoad, len(knownLoads)),
		knownFiles:   make(map[string]struct{}, len(knownLoads)),
		knownSymbols: make(map[string]string, symbolCount),
	}
	for i, l := range knownLoads {
		fixer.knownLoads[i] = knownLoad{
			name:  l.Name,
			after: append([]string(nil), l.After...),
		}
		fixer.knownFiles[l.Name] = struct{}{}
		for _, k := range l.Symbols {
			fixer.knownSymbols[k] = l.Name
		}
	}
	return fixer
}

// Fix removes unused loads from f and adds loads required by its rules.
// It should be called after FixFile and MergeFile, since those may introduce
// symbols that are not loaded. Fix calls File.Sync before processing loads.
func (fixer *LoadFixer) Fix(f *rule.File) {
	// Sync the file. We need File.Loads and File.Rules to contain inserted
	// statements and not deleted statements.
	f.Sync()

	// Scan load statements in the file. Keep track of loads of known files,
	// since these may be changed. Keep track of symbols loaded from unknown
	// files; we will not add loads for these.
	var loads []*rule.Load
	assignedSymbols := make(map[string]bool)
	otherLoadedKinds := make(map[string]bool)
	for _, l := range f.Loads {
		if _, ok := fixer.knownFiles[l.Name()]; ok {
			loads = append(loads, l)
			continue
		}
		for _, sym := range l.Symbols() {
			otherLoadedKinds[sym] = true
		}
	}

	// Make a map of all the symbols from known files used in this file.
	usedSymbols := make(map[string]map[string]bool)
	bzl.Walk(f.File, func(x bzl.Expr, stk []bzl.Expr) {
		var idents []*bzl.Ident

		if ce, ok := x.(*bzl.CallExpr); ok {
			if d, ok := ce.X.(*bzl.DotExpr); ok {
				if functionIdent, ok := d.X.(*bzl.Ident); ok {
					idents = append(idents, functionIdent)
				} else {
					return
				}
			} else {
				if functionIdent, ok := ce.X.(*bzl.Ident); ok {
					idents = append(idents, functionIdent)
				} else {
					return
				}
			}

			for _, arg := range ce.List {
				if argIdent, ok := arg.(*bzl.Ident); ok {
					idents = append(idents, argIdent)
				}
			}
		} else if d, ok := x.(*bzl.DotExpr); ok {
			if id, ok := d.X.(*bzl.Ident); ok {
				idents = append(idents, id)
			} else {
				return
			}
		} else if ae, ok := x.(*bzl.AssignExpr); ok {
			if id, ok := ae.LHS.(*bzl.Ident); ok && len(stk) == 1 {
				assignedSymbols[id.Name] = true
			} else if id, ok := ae.RHS.(*bzl.Ident); ok && !assignedSymbols[id.Name] {
				idents = append(idents, id)
			} else if l, ok := ae.RHS.(*bzl.ListExpr); ok {
				for _, e := range l.List {
					if id, ok := e.(*bzl.Ident); ok && !assignedSymbols[id.Name] {
						idents = append(idents, id)
					}
				}
			} else {
				return
			}
		} else {
			return
		}

		for _, id := range idents {
			file, ok := fixer.knownSymbols[id.Name]
			if !ok || otherLoadedKinds[id.Name] {
				continue
			}

			if usedSymbols[file] == nil {
				usedSymbols[file] = make(map[string]bool)
			}
			usedSymbols[file][id.Name] = true
		}
	})

	// Fix the load statements. The order is important, so we iterate over
	// the configured load order instead of knownFiles.
	for _, known := range fixer.knownLoads {
		file := known.name
		first := true
		for _, l := range loads {
			if l.Name() != file {
				continue
			}
			if first {
				fixLoad(l, file, usedSymbols[file], fixer.knownSymbols)
				first = false
			} else {
				fixLoad(l, file, nil, fixer.knownSymbols)
			}
			if l.IsEmpty() {
				l.Delete()
			}
		}
		if first {
			load := fixLoad(nil, file, usedSymbols[file], fixer.knownSymbols)
			if load != nil {
				index := newLoadIndex(f, known.after)
				load.Insert(f, index)
				loads = append(loads, load)
			}
		}
	}
}

// fixLoad updates a load statement with the given symbols. If load is nil,
// a new load may be created and returned. Symbols in symbols will be added
// to the load if they're not already present. Known symbols not in symbols
// will be removed if present. Other symbols will be preserved. If load is
// empty, nil is returned.
func fixLoad(load *rule.Load, file string, symbols map[string]bool, knownSymbols map[string]string) *rule.Load {
	if load == nil {
		if len(symbols) == 0 {
			return nil
		}
		load = rule.NewLoad(file)
	}

	for k := range symbols {
		load.Add(k)
	}
	for _, k := range load.Symbols() {
		if knownSymbols[k] != "" && !symbols[k] {
			load.Remove(k)
		}
	}

	return load
}

// newLoadIndex returns the index in stmts where a new load statement should
// be inserted. after is a list of function names that the load should not
// be inserted before. The load is also not inserted before the docstring of
// the file, since a string below a load is not a docstring.
func newLoadIndex(f *rule.File, after []string) int {
	index := 0
	for i, stmt := range f.File.Stmt {
		if _, ok := stmt.(*bzl.CommentBlock); ok {
			continue
		}
		if _, ok := stmt.(*bzl.StringExpr); ok {
			index = i + 1
		}
		break
	}
	for _, r := range f.Rules {
		for _, a := range after {
			if r.Kind() == a && r.Index() >= index {
				index = r.Index() + 1
			}
		}
	}
	return index
}

// CheckGazelleLoaded searches the given WORKSPACE file for a repository named
// "bazel_gazelle". If no such repository is found *and* the repo is not
// declared with a directive *and* at least one load statement mentions
// the repository, a descriptive error will be returned.
//
// This should be called after modifications have been made to WORKSPACE
// (i.e., after FixLoads) before writing it to disk.
func CheckGazelleLoaded(f *rule.File) error {
	needGazelle := false
	for _, l := range f.Loads {
		if strings.HasPrefix(l.Name(), "@bazel_gazelle//") {
			needGazelle = true
		}
	}
	if !needGazelle {
		return nil
	}
	for _, r := range f.Rules {
		if r.Name() == "bazel_gazelle" {
			return nil
		}
	}
	for _, d := range f.Directives {
		if d.Key != "repo" {
			continue
		}
		if fs := strings.Fields(d.Value); len(fs) > 0 && fs[0] == "bazel_gazelle" {
			return nil
		}
	}
	return fmt.Errorf(`%s: error: bazel_gazelle is not declared in WORKSPACE.
Without this repository, Gazelle cannot safely modify the WORKSPACE file.
See the instructions at https://github.com/bazelbuild/bazel-gazelle.
If the bazel_gazelle is declared inside a macro, you can suppress this error
by adding a comment like this to WORKSPACE:
    # gazelle:repo bazel_gazelle
`, f.Path)
}
