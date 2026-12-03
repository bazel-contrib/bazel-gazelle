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

// Printing of syntax trees.

package build

import (
	"github.com/bazel-contrib/buildtools/v10/build"
)

// FormatWithoutRewriting returns the formatted form of the given Starlark file.
// This function is mostly useful for tests only, please consider using `Format` instead.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.FormatWithoutRewriting instead.
//
//go:fix inline
func FormatWithoutRewriting(f *File) []byte {
	return build.FormatWithoutRewriting(f)
}

// Format rewrites the file and returns the formatted form of it.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.Format instead.
//
//go:fix inline
func Format(f *File) []byte {
	return build.Format(f)
}

// FormatWithRewriter rewites the file with custom rewriter and returns the formatted form of it
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.FormatWithRewriter instead.
//
//go:fix inline
func FormatWithRewriter(w *Rewriter, f *File) []byte {
	return build.FormatWithRewriter(w, f)
}

// FormatString returns the string form of the given expression.
//
// Deprecated: Use github.com/bazel-contrib/buildtools/v10/build.FormatString instead.
//
//go:fix inline
func FormatString(x Expr) string {
	return build.FormatString(x)
}
