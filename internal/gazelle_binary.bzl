# Copyright 2018 The Bazel Authors. All rights reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

load(
    "@bazel_gazelle_is_bazel_module//:defs.bzl",
    "GAZELLE_IS_BAZEL_MODULE",
    "GAZELLE_MODULE_VERSION",
)
load(
    "@io_bazel_rules_go//go:def.bzl",
    "GoArchive",
    "go_binary",
    "go_context",
)
load(
    "@io_bazel_rules_go//go/private:context.bzl",
    "CGO_ATTRS",
    "CGO_FRAGMENTS",
    "CGO_TOOLCHAINS",
)

_GO_TOOLCHAIN = "@io_bazel_rules_go//go:toolchain"

def _archive(data):
    return struct(
        importpath = data.importpath,
        importmap = data.importmap,
        file = data.export_file.path,
    )

def _compiler_path(tool):
    if tool.basename in ("compile", "compile.exe"):
        return tool.path
    return None

def _gazelle_main_impl(ctx):
    go = go_context(ctx)

    # With automatic execution groups, rules_go selects the Go SDK independently
    # of the optional C++ toolchain. Otherwise the default group may select a
    # different SDK. Run the generator with the SDK that built the archives.
    go_group_sdk = ctx.exec_groups["go"].toolchains[_GO_TOOLCHAIN].sdk
    use_go_group = go_group_sdk.root_file == go.sdk.root_file

    # A source-built SDK supplies the tool directory as a tree artifact.
    # Keep it as an input and select the compiler when Args expands it.
    compiler_inputs = [tool for tool in go.sdk.tools.to_list() if tool.is_directory or _compiler_path(tool)]
    langs_file = ctx.actions.declare_file(ctx.label.name + ".go")

    # Let the target compiler check constructors against the same packages
    # that will be linked into the generated binary.
    v1 = ctx.attr._v1_language[GoArchive].data
    v2 = ctx.attr._v2_language[GoArchive].data
    extensions = [lang[GoArchive].data for lang in ctx.attr.languages]
    manifest = ctx.actions.declare_file(ctx.label.name + ".json")
    ctx.actions.write(manifest, json.encode(struct(
        v1 = _archive(v1),
        v2 = _archive(v2),
        extensions = [_archive(ext) for ext in extensions],
    )))
    args = ctx.actions.args()
    args.add("-o", langs_file)
    args.add_all("-compiler", compiler_inputs, map_each = _compiler_path)
    args.add("-manifest", manifest)
    ctx.actions.run(
        outputs = [langs_file],
        inputs = compiler_inputs + [manifest, v1.export_file, v2.export_file] + [ext.export_file for ext in extensions],
        executable = ctx.executable._go_generator if use_go_group else ctx.executable._generator,
        exec_group = "go" if use_go_group else None,
        arguments = [args],
        env = go.env,
        mnemonic = "GazelleMain",
        toolchain = _GO_TOOLCHAIN,
    )
    return DefaultInfo(files = depset([langs_file]))

gazelle_main = rule(
    implementation = _gazelle_main_impl,
    attrs = {
        "languages": attr.label_list(
            doc = """A list of language extensions the Gazelle binary will use.

            Each extension must be a [go_library] or something compatible. Each extension
            must export a function named `NewLanguage` with no parameters that returns
            a value assignable to [Language], or for Gazelle v2, a function named `NewV2`
            that returns a value assignable to [v2/language.Language].""",
            providers = [GoArchive],
            mandatory = True,
            allow_empty = False,
        ),
        "_generator": attr.label(
            default = Label("//cmd/generate_gazelle_binary_languages"),
            cfg = "exec",
            executable = True,
        ),
        "_go_generator": attr.label(
            default = Label("//cmd/generate_gazelle_binary_languages"),
            cfg = config.exec(exec_group = "go"),
            executable = True,
        ),
        "_go_context_data": attr.label(default = "@io_bazel_rules_go//:go_context_data"),
        "_v1_language": attr.label(default = Label("//language"), providers = [GoArchive]),
        "_v2_language": attr.label(default = Label("//v2/language"), providers = [GoArchive]),
    } | CGO_ATTRS,
    fragments = CGO_FRAGMENTS,
    toolchains = [_GO_TOOLCHAIN] + CGO_TOOLCHAINS,
    exec_groups = {"go": exec_group(toolchains = [_GO_TOOLCHAIN])},
)

def gazelle_binary(name, languages, version = 0, **kwargs):
    """Builds a Gazelle binary with the requested language extensions."""

    if version not in (0, 1, 2):
        fail("gazelle_binary version must be 0, 1, or 2")
    if version == 0:
        version = _get_gazelle_major_version()

    languages = languages_for_version(languages, version)

    main_name = name + "_main"
    gazelle_main(
        name = main_name,
        languages = languages,
        testonly = kwargs.get("testonly", False),
        visibility = ["//visibility:private"],
    )
    binary_deps = list(languages) + [
        Label("//v2/compat"),
        Label("//v2/language"),
    ]
    go_binary(
        name = name,
        srcs = [main_name],
        deps = binary_deps,
        embed = [Label("//v2/cmd/gazelle:gazelle_lib") if version == 2 else Label("//cmd/gazelle:gazelle_lib")],
        **kwargs
    )

def _get_gazelle_major_version():
    """Parses a version string and returns either 1 or 2.

    Returns 1 if the major version is 0 or 1 or when building in WORKSPACE mode.
    Very little difference in behavior is expected between these versions.

    Returns 2 if the major version is 2 or unset. When the major version is not
    set, it's assumed to be a development version.
    """
    if not GAZELLE_IS_BAZEL_MODULE:
        return 1
    if not GAZELLE_MODULE_VERSION:
        return 2
    parts = GAZELLE_MODULE_VERSION.split(".", 1)
    if not parts:
        fail("Invalid version format: '{}'".format(GAZELLE_MODULE_VERSION))
    major = parts[0]
    if major == "0" or major == "1":
        return 1
    elif major == "2":
        return 2
    else:
        fail("Unsupported Gazelle major version: {}. Only versions 0, 1, and 2 are supported.".format(major))

def languages_for_version(languages, version):
    """Adds //language/defaults and ignores //language/bazel/visibility in v2"""
    if version != 2:
        return languages
    result = []
    has_defaults = False
    for lang in languages:
        lang_package = language_package(lang)
        if lang_package == "language/bazel/visibility":
            # Replaced by //language/defaults in v2
            continue
        if lang_package == "language/defaults":
            # defaults requested explicitly.
            has_defaults = True
        result.append(lang)
    if not has_defaults:
        # Add defaults to the front of the list if it wasn't requested.
        result = [Label("//language/defaults")] + result
    return result

def language_package(name):
    """Returns the package path for a language label without resolving it.

    Callers pass label strings from their own repository; we must not call
    Label() on those strings inside macros.
    """
    if type(name) == "Label":
        return name.package

    path = name
    if path.startswith("@") and "//" in path:
        path = path.split("//", 1)[1]
    elif path.startswith("//"):
        path = path[2:]
    return path.split(":", 1)[0]
