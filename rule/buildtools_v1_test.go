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

package rule

import (
	bzl "github.com/bazel-contrib/buildtools/v10/build"
	v1bzl "github.com/bazelbuild/buildtools/build"
)

// Extensions may still import github.com/bazelbuild/buildtools, the module
// path of buildtools before v10. Its v1 aliases the v10 types used in this
// package's API, but its v0 pseudo-versions define distinct types that can't be
// mixed with them. Importing v1 here keeps the requirement on it in go.mod,
// which makes minimal version selection upgrade extensions from v0 to v1.
var _ *bzl.File = (*v1bzl.File)(nil)
