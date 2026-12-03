/*
Copyright 2016 Google LLC

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    https://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package build implements parsing and printing of BUILD files.
package build

import (
	"github.com/bazel-contrib/buildtools/v10/build"
)

// A Position describes the position between two bytes of input.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.Position instead.
//
//go:fix inline
type Position = build.Position

// An Expr represents an input element.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.Expr instead.
//
//go:fix inline
type Expr = build.Expr

// A Comment represents a single # comment.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.Comment instead.
//
//go:fix inline
type Comment = build.Comment

// Comments collects the comments associated with an expression.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.Comments instead.
//
//go:fix inline
type Comments = build.Comments

// A File represents an entire BUILD or .bzl file.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.File instead.
//
//go:fix inline
type File = build.File

// A CommentBlock represents a top-level block of comments separate
// from any rule.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.CommentBlock instead.
//
//go:fix inline
type CommentBlock = build.CommentBlock

// An Ident represents an identifier.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.Ident instead.
//
//go:fix inline
type Ident = build.Ident

// An TypedIdent represents an identifier with type annotation: "foo: int".
//
// May occur as a statement ("var statement") or as the LHS of AssignExpr when used as a statement.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.TypedIdent instead.
//
//go:fix inline
type TypedIdent = build.TypedIdent

// A TypeAppExpr represents a type application: a type_name followed by a type_list: struct[{"name": str}, ...], typing.Sequence[int].
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.TypeAppExpr instead.
//
//go:fix inline
type TypeAppExpr = build.TypeAppExpr

// An EllipsisExpr represents the '...' token in a type_arg.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.EllipsisExpr instead.
//
//go:fix inline
type EllipsisExpr = build.EllipsisExpr

// BranchStmt represents a `pass`, `break`, or `continue` statement.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.BranchStmt instead.
//
//go:fix inline
type BranchStmt = build.BranchStmt

// A LiteralExpr represents a literal number.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.LiteralExpr instead.
//
//go:fix inline
type LiteralExpr = build.LiteralExpr

// A StringExpr represents a single literal string.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.StringExpr instead.
//
//go:fix inline
type StringExpr = build.StringExpr

// An End represents the end of a parenthesized or bracketed expression.
// It is a place to hang comments.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.End instead.
//
//go:fix inline
type End = build.End

// A CallExpr represents a function call expression: X(List).
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.CallExpr instead.
//
//go:fix inline
type CallExpr = build.CallExpr

// A DotExpr represents a field selector: X.Name.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.DotExpr instead.
//
//go:fix inline
type DotExpr = build.DotExpr

// A Comprehension represents a list comprehension expression: [X for ... if ...].
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.Comprehension instead.
//
//go:fix inline
type Comprehension = build.Comprehension

// A ForClause represents a for clause in a list comprehension: for Var in Expr.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.ForClause instead.
//
//go:fix inline
type ForClause = build.ForClause

// An IfClause represents an if clause in a list comprehension: if Cond.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.IfClause instead.
//
//go:fix inline
type IfClause = build.IfClause

// A KeyValueExpr represents a dictionary entry: Key: Value.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.KeyValueExpr instead.
//
//go:fix inline
type KeyValueExpr = build.KeyValueExpr

// A DictExpr represents a dictionary literal: { List }.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.DictExpr instead.
//
//go:fix inline
type DictExpr = build.DictExpr

// A ListExpr represents a list literal: [ List ].
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.ListExpr instead.
//
//go:fix inline
type ListExpr = build.ListExpr

// A SetExpr represents a set literal: { List }.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.SetExpr instead.
//
//go:fix inline
type SetExpr = build.SetExpr

// A TupleExpr represents a tuple literal: (List)
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.TupleExpr instead.
//
//go:fix inline
type TupleExpr = build.TupleExpr

// A UnaryExpr represents a unary expression: Op X.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.UnaryExpr instead.
//
//go:fix inline
type UnaryExpr = build.UnaryExpr

// A BinaryExpr represents a binary expression: X Op Y.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.BinaryExpr instead.
//
//go:fix inline
type BinaryExpr = build.BinaryExpr

// An AssignExpr represents a binary expression with `=`: LHS = RHS.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.AssignExpr instead.
//
//go:fix inline
type AssignExpr = build.AssignExpr

// A ParenExpr represents a parenthesized expression: (X).
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.ParenExpr instead.
//
//go:fix inline
type ParenExpr = build.ParenExpr

// A SliceExpr represents a slice expression: expr[from:to] or expr[from:to:step] .
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.SliceExpr instead.
//
//go:fix inline
type SliceExpr = build.SliceExpr

// An IndexExpr represents an index expression: X[Y].
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.IndexExpr instead.
//
//go:fix inline
type IndexExpr = build.IndexExpr

// A Function represents the common parts of LambdaExpr and DefStmt
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.Function instead.
//
//go:fix inline
type Function = build.Function

// A LambdaExpr represents a lambda expression: lambda Var: Expr.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.LambdaExpr instead.
//
//go:fix inline
type LambdaExpr = build.LambdaExpr

// ConditionalExpr represents the conditional: X if TEST else ELSE.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.ConditionalExpr instead.
//
//go:fix inline
type ConditionalExpr = build.ConditionalExpr

// A LoadStmt loads another module and binds names from it:
// load(Module, "x", y="foo").
//
// The AST is slightly unfaithful to the concrete syntax here because
// Skylark's load statement, so that it can be implemented in Python,
// binds some names (like y above) with an identifier and some (like x)
// without.  For consistency we create fake identifiers for all the
// strings.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.LoadStmt instead.
//
//go:fix inline
type LoadStmt = build.LoadStmt

// A TypeAliasStmt represents a type alias definition: "type Foo = int" or "type Foo[T, U] = dict[T, U]".
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.TypeAliasStmt instead.
//
//go:fix inline
type TypeAliasStmt = build.TypeAliasStmt

// A DefStmt represents a function definition expression: def foo(List):.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.DefStmt instead.
//
//go:fix inline
type DefStmt = build.DefStmt

// A ReturnStmt represents a return statement: return f(x).
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.ReturnStmt instead.
//
//go:fix inline
type ReturnStmt = build.ReturnStmt

// A ForStmt represents a for loop block: for x in range(10):.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.ForStmt instead.
//
//go:fix inline
type ForStmt = build.ForStmt

// An IfStmt represents an if-else block: if x: ... else: ... .
// `elif`s are treated as a chain of `IfStmt`s.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.IfStmt instead.
//
//go:fix inline
type IfStmt = build.IfStmt
