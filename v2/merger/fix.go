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
	var assignedSymbols map[string]bool
	var otherLoadedKinds map[string]bool
	for _, l := range f.Loads {
		if _, ok := fixer.knownFiles[l.Name()]; ok {
			loads = append(loads, l)
			continue
		}
		l.ForEachSymbol(func(sym string) {
			if otherLoadedKinds == nil {
				otherLoadedKinds = make(map[string]bool)
			}
			otherLoadedKinds[sym] = true
		})
	}

	// Make a map of all the symbols from known files used in this file.
	// Use a specialized AST walk instead of generic bzl.Walk to skip leaf
	// expressions (StringExpr, LiteralExpr, Ident, CommentBlock, LoadStmt)
	// without allocating stack or ident slices.
	usedSymbols := make(map[string]map[string]bool, len(loads)+1)
	recordIdent := func(name string) {
		file, ok := fixer.knownSymbols[name]
		if !ok {
			return
		}
		if otherLoadedKinds != nil && otherLoadedKinds[name] {
			return
		}
		m := usedSymbols[file]
		if m == nil {
			m = make(map[string]bool, 4)
			usedSymbols[file] = m
		}
		m[name] = true
	}

	var scan func(x bzl.Expr, topLevel bool)
	scan = func(x bzl.Expr, topLevel bool) {
		switch v := x.(type) {
		case nil, *bzl.StringExpr, *bzl.LiteralExpr, *bzl.Ident, *bzl.CommentBlock, *bzl.LoadStmt, *bzl.BranchStmt:
			return
		case *bzl.CallExpr:
			if d, ok := v.X.(*bzl.DotExpr); ok {
				if id, ok := d.X.(*bzl.Ident); ok {
					recordIdent(id.Name)
					for _, arg := range v.List {
						if argIdent, ok := arg.(*bzl.Ident); ok {
							recordIdent(argIdent.Name)
						}
					}
				}
			} else if id, ok := v.X.(*bzl.Ident); ok {
				recordIdent(id.Name)
				for _, arg := range v.List {
					if argIdent, ok := arg.(*bzl.Ident); ok {
						recordIdent(argIdent.Name)
					}
				}
			}
			if _, isIdent := v.X.(*bzl.Ident); !isIdent {
				scan(v.X, false)
			}
			for _, arg := range v.List {
				switch arg.(type) {
				case *bzl.StringExpr, *bzl.LiteralExpr, *bzl.Ident:
				default:
					scan(arg, false)
				}
			}
		case *bzl.AssignExpr:
			if id, ok := v.LHS.(*bzl.Ident); ok && topLevel {
				if assignedSymbols == nil {
					assignedSymbols = make(map[string]bool)
				}
				assignedSymbols[id.Name] = true
			} else if id, ok := v.RHS.(*bzl.Ident); ok {
				if assignedSymbols == nil || !assignedSymbols[id.Name] {
					recordIdent(id.Name)
				}
			} else if l, ok := v.RHS.(*bzl.ListExpr); ok {
				for _, e := range l.List {
					if id, ok := e.(*bzl.Ident); ok {
						if assignedSymbols == nil || !assignedSymbols[id.Name] {
							recordIdent(id.Name)
						}
					}
				}
			}
			if _, isIdent := v.LHS.(*bzl.Ident); !isIdent {
				scan(v.LHS, false)
			}
			switch v.RHS.(type) {
			case *bzl.StringExpr, *bzl.LiteralExpr, *bzl.Ident:
			default:
				scan(v.RHS, false)
			}
		case *bzl.ListExpr:
			for _, e := range v.List {
				switch e.(type) {
				case *bzl.StringExpr, *bzl.LiteralExpr, *bzl.Ident:
				default:
					scan(e, false)
				}
			}
		case *bzl.DotExpr:
			if id, ok := v.X.(*bzl.Ident); ok {
				recordIdent(id.Name)
				return
			}
			scan(v.X, false)
		case *bzl.BinaryExpr:
			scan(v.X, false)
			scan(v.Y, false)
		case *bzl.DictExpr:
			for _, kv := range v.List {
				scan(kv.Key, false)
				scan(kv.Value, false)
			}
		case *bzl.KeyValueExpr:
			scan(v.Key, false)
			scan(v.Value, false)
		case *bzl.TupleExpr:
			for _, e := range v.List {
				scan(e, false)
			}
		case *bzl.SetExpr:
			for _, e := range v.List {
				scan(e, false)
			}
		case *bzl.ParenExpr:
			scan(v.X, false)
		case *bzl.UnaryExpr:
			scan(v.X, false)
		case *bzl.IndexExpr:
			scan(v.X, false)
			scan(v.Y, false)
		case *bzl.SliceExpr:
			scan(v.X, false)
			if v.From != nil {
				scan(v.From, false)
			}
			if v.To != nil {
				scan(v.To, false)
			}
			if v.Step != nil {
				scan(v.Step, false)
			}
		case *bzl.Comprehension:
			scan(v.Body, false)
			for _, c := range v.Clauses {
				scan(c, false)
			}
		case *bzl.IfClause:
			scan(v.Cond, false)
		case *bzl.ForClause:
			scan(v.Vars, false)
			scan(v.X, false)
		case *bzl.ConditionalExpr:
			scan(v.Then, false)
			scan(v.Test, false)
			scan(v.Else, false)
		case *bzl.LambdaExpr:
			for _, p := range v.Params {
				scan(p, false)
			}
			for _, b := range v.Body {
				scan(b, false)
			}
		case *bzl.DefStmt:
			for _, p := range v.Params {
				scan(p, false)
			}
			for _, b := range v.Body {
				scan(b, false)
			}
		case *bzl.IfStmt:
			scan(v.Cond, false)
			for _, b := range v.True {
				scan(b, false)
			}
			for _, b := range v.False {
				scan(b, false)
			}
		case *bzl.ForStmt:
			scan(v.Vars, false)
			scan(v.X, false)
			for _, b := range v.Body {
				scan(b, false)
			}
		case *bzl.ReturnStmt:
			if v.Result != nil {
				scan(v.Result, false)
			}
		case *bzl.File:
			for _, stmt := range v.Stmt {
				scan(stmt, true)
			}
		default:
			bzl.WalkOnce(v, func(child *bzl.Expr) {
				scan(*child, false)
			})
		}
	}
	if f.File != nil {
		for _, stmt := range f.File.Stmt {
			scan(stmt, true)
		}
	}

	// Fix the load statements. The order is important, so we iterate over
	// the configured load order instead of knownFiles.
	for _, known := range fixer.knownLoads {
		file := known.name
		used := usedSymbols[file]
		first := true
		for _, l := range loads {
			if l.Name() != file {
				continue
			}
			if first {
				fixLoad(l, file, used, fixer.knownSymbols)
				first = false
			} else {
				fixLoad(l, file, nil, fixer.knownSymbols)
			}
			if l.IsEmpty() {
				l.Delete()
			}
		}
		if first && len(used) > 0 {
			load := fixLoad(nil, file, used, fixer.knownSymbols)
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
	load.RemoveUnusedKnown(knownSymbols, symbols)

	return load
}

// newLoadIndex returns the index in stmts where a new load statement should
// be inserted. after is a list of function names that the load should not
// be inserted before.
func newLoadIndex(f *rule.File, after []string) int {
	if len(after) == 0 {
		return 0
	}
	index := 0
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
