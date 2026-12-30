# Copyright 2023 The Bazel Authors. All rights reserved.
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

load("@bazel_skylib//lib:paths.bzl", "paths")
load("//internal:common.bzl", "env_execute", "executable_extension", "path_str", "watch")
load("//internal:env.bzl", "host_network_env", "host_vcs_env", "parse_go_env_file", "resolve_env", "resolve_go_env")
load("//internal:go_repository.bzl", "go_repository")
load(
    ":default_gazelle_overrides.bzl",
    "DEFAULT_BUILD_EXTRA_ARGS_BY_PATH",
    "DEFAULT_BUILD_FILE_GENERATION_BY_PATH",
    "DEFAULT_DIRECTIVES_BY_PATH",
)
load(":go_mod.bzl", "add_sums", "go_sum_info", "parse_go_mod", "parse_go_sum", "parse_go_work")
load(":go_repository_config.bzl", "go_repository_config")
load(
    ":goproxy.bzl",
    "download_mod_files",
    "get_required_mod_files",
    "make_mod_file_facts",
    "make_module_sum_facts",
    "read_mod_file_facts",
    "read_module_sum_facts",
    "required_mod_file",
)
load(":semver.bzl", "semver")
load(":utils.bzl", "drop_nones", "extension_metadata", "get_directive_value")

visibility([
    "//",
    "//tests/bzlmod/...",
])

_SHARED_REPOS = [
    "github.com/golang/protobuf",
    "google.golang.org/protobuf",
]

def _go_mod_tidy_config_impl(ctx):  # type: (repository_ctx) -> None
    modules = []
    for marker, encoded in ctx.attr.modules.items():
        module = json.decode(encoded)
        module["dir"] = str(ctx.path(marker).dirname.dirname)
        modules.append(module)

    # Bazel 7 paths contain UTF-8 bytes on Unix and Unicode characters on Windows.
    ctx.file("modules.json", json.encode_indent(modules), legacy_utf8 = ctx.os.name.startswith("windows"))
    ctx.file("BUILD.bazel", "exports_files(['modules.json'])\n")

_go_mod_tidy_config = repository_rule(
    implementation = _go_mod_tidy_config_impl,
    attrs = {"modules": attr.label_keyed_string_dict()},
    local = True,
)

def go_deps_impl(module_ctx):  # type: (module_ctx) -> Any
    module_ctx = _wrap_module_ctx_for_testability(module_ctx)

    # Identify the root module and process config and overrides.
    # If this is an isolated go_deps instance, there will be only one module,
    # and we treat it as the root, even if it's not.
    module_ctx.report_progress("gathering version requirements")
    root_module = None
    config_tag = None
    archive_overrides = {}  # Go module path => archive_override tag
    module_overrides = {}  # Go module path => module_override tag
    gazelle_overrides = {}  # Go module path => gazelle_override tag
    gazelle_default_attributes = None
    for module in module_ctx.modules:
        if _module_acts_as_root(module_ctx, module):
            root_module = module
            config_tag = _get_only_tag(module_ctx, module, "config")
            gazelle_default_attributes = _get_only_tag(module_ctx, module, "gazelle_default_attributes")
        else:
            # Like overrides, these defaults would silently do nothing.
            _fail_on_non_root_overrides(module_ctx, module, "gazelle_default_attributes")
        _process_overrides(module_ctx, module, "archive_override", archive_overrides)
        _process_overrides(module_ctx, module, "module_override", module_overrides, archive_overrides)
        _process_overrides(module_ctx, module, "gazelle_override", gazelle_overrides)
    if module_ctx.failed():
        return None
    for override in gazelle_overrides.values():
        _check_directives(module_ctx, override.directives)
    if gazelle_default_attributes:
        _check_directives(module_ctx, gazelle_default_attributes.directives)
    if module_ctx.failed():
        return None

    # Bazel only includes modules that use the extension in module_ctx.modules,
    # so the root module may be absent if only dependencies use go_deps. In
    # that case, there are no root requirements, config, or overrides.
    root_module_tags = root_module.tags.module if root_module else []

    if config_tag and config_tag.version_selection:
        version_selection_mode = config_tag.version_selection
    elif root_module and (root_module.tags.module or root_module.tags.from_file):
        # Use 'go list -m' to select versions accurately.
        version_selection_mode = SLOW_CORRECT_MODE
    else:
        # The root module doesn't use go_deps, so we're here because of a
        # dependency, and Go might not be part of the build. Use Starlark
        # version selection to avoid downloading the Go toolchain.
        version_selection_mode = FAST_IMPRECISE_MODE

    # go_env_overrides is explicit settings from go_deps.config. This gets
    # passed to go_repository_config in both fast and slow mode. We apply
    # it to the environment loaded below in slow mode too.
    go_env_overrides = {}
    if config_tag:
        go_env_overrides = resolve_env(
            module_ctx,
            direct = config_tag.go_env,
            inherit = config_tag.go_env_inherit,
            reserved = [
                "GOCACHE",
                "GOMODCACHE",
                "GOPATH",
                "GOROOT",
                "GOROOT_LABEL",
            ],
        )

    if version_selection_mode == SLOW_CORRECT_MODE:
        # Resolve GOROOT and the cache directories to run the go tool. 'go list -m'
        # may download go.mod files and verify checksums, so like go_repository,
        # pass the host's HTTP proxy, TLS, and VCS settings through. Explicit
        # settings from the cache repo and go_deps.config take precedence.
        cache_go_env_label = Label("@bazel_gazelle_go_repository_cache//:go.env")
        go_exec_env = (
            host_network_env(module_ctx.os.environ) |
            host_vcs_env(module_ctx.os.environ) |
            resolve_go_env(
                module_ctx,
                parse_go_env_file(module_ctx, cache_go_env_label) | go_env_overrides,
                cache_go_env_label,
            )
        )

        # git needs HOME, but go should ignore the user's go env file unless
        # GOENV names one; go treats an empty GOENV as unset.
        if not go_exec_env.get("GOENV"):
            go_exec_env["GOENV"] = "off"
        go_tool = go_exec_env["GOROOT"] + "/bin/go" + executable_extension(module_ctx)
        watch(module_ctx, go_tool)
        go_version_str = _go_version(module_ctx, go_tool, go_exec_env)
        if module_ctx.failed():
            return None
    else:
        # Don't resolve the Go environment in fast mode: resolve_go_env runs
        # 'go env', which forces the Go SDK to be downloaded. In fast mode, we
        # want to avoid downloading the Go SDK unless Go is actually part of
        # the build.
        go_exec_env = None
        go_tool = None
        go_version_str = "1.24"  # dummy version, for synthetic go.work, not used

    # Create a scratch Go workspace (with a synthetic go.work and go.mod file)
    # expressing constraints from go_deps tags, linking with go.mod files
    # provided by go_deps.from_file.
    workspace = _create_workspace_from_tags(
        module_ctx,
        go_version_str,
        should_write_files = version_selection_mode == SLOW_CORRECT_MODE,
    )
    if module_ctx.failed() or workspace == None:
        return None
    bazel_go_modules, required_mods, replacements, sums = workspace
    root_required_mods = _get_root_required_mods(required_mods)
    required_mod_files_from_workspace = get_required_mod_files(required_mods, replacements)
    required_mod_files = required_mod_files_from_workspace | read_mod_file_facts(module_ctx)

    if version_selection_mode == SLOW_CORRECT_MODE:
        # Download the .mod files that 'go list -m' is likely to need with Bazel's
        # downloader, so they can be mirrored and cached like other external files.
        download_dir, new_sha256 = download_mod_files(module_ctx, go_exec_env, required_mod_files)
        if module_ctx.failed():
            return None
        list_env = go_exec_env | {"GOPROXY": _file_url(download_dir) + "," + go_exec_env["GOPROXY"]}
        required_mod_files.update(new_sha256)

        # Run 'go list -m' in the scratch workspace to select versions of Go modules.
        module_ctx.report_progress("selecting versions with 'go list -m'")
        go_modules = _select_module_versions_slow_correct(
            module_ctx,
            go_tool,
            list_env,
            bazel_go_modules,
            module_overrides,
        )
        if module_ctx.failed():
            return None

        # Collect and re-download additional .mod files that 'go list' needed
        # using Bazel's downloader.
        required_mod_files_missing = {
            required_mod_file(m.importpath, m.version): None
            for m in go_modules.values()
            if required_mod_file(m.importpath, m.version) not in required_mod_files and
               m.need_go_mod
        }
        _, new_sha256 = download_mod_files(module_ctx, go_exec_env, required_mod_files_missing)
        required_mod_files.update(new_sha256)

        # Find sums for selected modules that have a sum at some other version.
        # Plain Go would record these in go.work.sum.
        module_ctx.report_progress("downloading modules with missing sums")
        go_modules, sum_facts = _find_missing_sums(
            module_ctx,
            go_tool,
            list_env,
            go_modules,
            sums,
            archive_overrides,
        )
    else:
        go_modules = _select_module_versions_fast_imprecise(
            bazel_go_modules,
            required_mods,
            sums,
            replacements,
            module_overrides,
        )
        sum_facts = {}

    # Overrides can't be applied to Go modules provided by Bazel modules, and
    # silently ignoring them would be confusing.
    _fail_on_bazel_module_overrides(module_ctx, archive_overrides.keys(), bazel_go_modules, "archive_override")
    _fail_on_bazel_module_overrides(module_ctx, module_overrides.keys(), bazel_go_modules, "module_override")
    _fail_on_bazel_module_overrides(module_ctx, gazelle_overrides.keys(), bazel_go_modules, "gazelle_override")
    if module_ctx.failed():
        return None

    # Declare a go_repository for each Go module that wasn't provided by a Bazel
    # module. We declare go_repository for a module even if we don't have a sum
    # after _find_missing_sums. That probably means it's an indirect test
    # dependency that's not needed, but if it's actually needed, go_repository
    # can provide a more targeted error message.
    module_ctx.report_progress("declaring repositories")
    reserved_repo_names = _collect_reserved_repo_names(module_ctx, bazel_go_modules)
    _check_for_version_conflict(
        module_ctx,
        go_modules,
        bazel_go_modules,
        root_module_tags,
        root_required_mods,
        replacements,
        archive_overrides,
        _get_checks_reporter(module_ctx, root_module),
        reserved_repo_names,
    )
    if module_ctx.failed():
        return None

    _fail_on_unmatched_overrides(module_ctx, archive_overrides.keys(), go_modules, "archive_override")
    _fail_on_unmatched_overrides(module_ctx, module_overrides.keys(), go_modules, "module_override")
    _fail_on_unmatched_overrides(module_ctx, gazelle_overrides.keys(), go_modules, "gazelle_override")
    if module_ctx.failed():
        return None

    # Build a map of tool targets, and track which modules are direct dependencies
    # of the main Bazel module.
    tool_targets, direct_deps, direct_dev_deps = _index_tool_targets(
        module_ctx,
        bazel_go_modules,
        root_required_mods,
        module_overrides,
    )
    if module_ctx.failed():
        return None

    # Declare a go_repository for each selected Go module that is not provided
    # by a Bazel module. Repo name collisions were checked in
    # _check_for_version_conflict.
    tidy_modules = {}
    generate_mod_tidy_config = config_tag != None and config_tag.generate_mod_tidy_config
    for go_module in go_modules.values():
        if not _should_declare_go_repository(module_ctx, go_module):
            continue
        go_repository_args = {
            "name": go_module.repo_name,
            "importpath": go_module.importpath,
            "debug_mode": config_tag != None and config_tag.debug_mode,
            "internal_only_do_not_use_apparent_name": go_module.repo_name,
        }
        archive_override = archive_overrides.get(go_module.importpath)
        if archive_override:
            go_repository_args.update({
                "urls": archive_override.urls,
                "strip_prefix": archive_override.strip_prefix,
                "sha256": archive_override.sha256,
                "patches": archive_override.patches,
                "patch_args": _get_patch_args(archive_override),
                "patch_cmds": archive_override.patch_cmds,
            })
        else:
            go_repository_args.update({
                "version": go_module.version,
                "sum": go_module.sum,
                "replace": go_module.replace_path,
                "local_path": go_module.local_path,
            })
        module_override = module_overrides.get(go_module.importpath)
        if module_override:
            go_repository_args.update({
                "patches": module_override.patches,
                "patch_args": _get_patch_args(module_override),
                "patch_cmds": module_override.patch_cmds,
            })
        gazelle_attrs = _gazelle_attributes_for_module(
            go_module.importpath,
            gazelle_overrides,
            gazelle_default_attributes,
        )
        go_repository_args.update({
            "build_directives": gazelle_attrs.directives,
            "build_file_generation": gazelle_attrs.build_file_generation,
            "build_extra_args": gazelle_attrs.build_extra_args,
        })
        if generate_mod_tidy_config and (go_repository_args.get("patches") or go_repository_args.get("patch_cmds")):
            go_repository_args["internal_only_do_not_use_generate_mod_tidy_config"] = True
            tidy_modules["@{}//_bazel_go_mod_tidy:ROOT".format(go_module.repo_name)] = json.encode({
                "path": go_module.importpath,
                "version": go_module.pre_replace_version or go_module.version,
                "replace": go_module.local_path or go_module.replace_path or go_module.importpath,
                "replace_version": go_module.version if go_module.replace_path else None,
            })
        module_ctx.declare_repo(go_repository, **go_repository_args)

    if generate_mod_tidy_config:
        module_ctx.declare_repo(
            _go_mod_tidy_config,
            name = "bazel_gazelle_go_mod_tidy_config",
            modules = tidy_modules,
        )
        manifest_deps = direct_dev_deps if module_ctx.is_dev_dependency(config_tag) else direct_deps
        manifest_deps.append("bazel_gazelle_go_mod_tidy_config")

    if "rules_proto" not in reserved_repo_names:
        # The BUILD files of Go modules may still load proto rules from
        # @rules_proto, which Gazelle no longer depends on. Generate a
        # compatibility shim with that name that forwards the loads to
        # @com_google_protobuf. Since this repo is generated by the go_deps
        # extension, it is visible to the Go module repos generated by the same
        # extension under exactly this name. See
        # https://github.com/bazel-contrib/bazel-gazelle/issues/2358.
        module_ctx.declare_repo(_rules_proto_compat, name = "rules_proto")

    # Declare a repo with configuration files for Gazelle and rules_go.
    # Gazelle especially needs instructions for resolving cross-repo imports
    # from within each go_repository.
    # TODO(#2413): refactor go_repository_config. For now, repo names of Go
    # modules provided by Bazel modules must be canonical and start with "@".
    # Also, include entries for modules not in root directories.
    def _repo_name_for_config(info):
        return "@" + info.repo_name if info.go_mod_label else info.repo_name

    module_ctx.declare_repo(
        go_repository_config,
        name = "bazel_gazelle_go_repository_config",
        repo_names = {
            m.importpath: _repo_name_for_config(m)
            for m in go_modules.values()
        },
        module_names = {
            _repo_name_for_config(info): info.bazel_dep_name
            for info in bazel_go_modules.values()
        },
        prefix_dirs = {
            info.importpath: info.go_mod_label.package
            for info in bazel_go_modules.values()
            if info.go_mod_label.package
        },
        tool_targets = tool_targets,
        build_naming_conventions = drop_nones({
            go_modules[path].repo_name: get_directive_value(
                _gazelle_attributes_for_module(
                    path,
                    gazelle_overrides,
                    gazelle_default_attributes,
                ).directives,
                "go_naming_convention",
            )
            for path in go_modules
        }),
        go_env_overrides = go_env_overrides,
        dep_files = sorted([
            info.go_mod_label.package + "/" + info.go_mod_label.name if info.go_mod_label.package else info.go_mod_label.name
            for info in bazel_go_modules.values()
            if info.is_root
        ]),
    )

    # Return metadata indicating this extension is reproducible so that no
    # MODULE.bazel.lock is needed, and list the direct dependencies so that
    # 'bazel mod tidy' can update use_repo.
    # Only include bazel_gazelle_go_repository_config in direct dependencies for
    # gazelle and rules_go; it shouldn't be generally available.
    # Don't include common repo names if this is an isolated go_deps instance.
    if (root_module and
        root_module.name in ("gazelle", "rules_go", "gazelle_bcr_go_mod_tests", "gazelle_bcr_go_work_tests") and
        not getattr(module_ctx, "is_isolated", False)):
        direct_deps.append("bazel_gazelle_go_repository_config")
    if getattr(module_ctx, "is_isolated", False):
        shared_repo_names = [
            _get_repo_name(path, bazel_go_modules, module_overrides)
            for path in _SHARED_REPOS
        ]
        direct_deps = [dep for dep in direct_deps if dep not in shared_repo_names]
        direct_dev_deps = [dep for dep in direct_dev_deps if dep not in shared_repo_names]

    # Only store facts for .mod files needed by this evaluation: those mentioned
    # in require directives and those 'go list -m' needed. Facts from earlier
    # evaluations that are no longer needed are dropped, so stale versions
    # don't accumulate in MODULE.bazel.lock.
    needed_mod_files = list(required_mod_files_from_workspace) + [
        required_mod_file(m.importpath, m.version)
        for m in go_modules.values()
        if m.need_go_mod
    ]
    facts = make_mod_file_facts({m: required_mod_files.get(m) for m in needed_mod_files})
    facts |= make_module_sum_facts(sum_facts)
    return extension_metadata(
        module_ctx,
        root_module_direct_deps = direct_deps,
        root_module_direct_dev_deps = direct_dev_deps,
        reproducible = True,
        facts = facts,
    )

def _go_module_info(
        *,
        importpath,
        repo_name,
        version = None,
        pre_replace_version = None,
        sum = None,
        replace_path = None,
        local_path = None,
        go_mod_label = None,
        need_go_mod = False):
    """
    Tracks information about a resolved Go module

    Args:
        importpath: the Go module path
        repo_name: name to use when generating go_repository declarations or
            labels that point to a repo containing Go code. If the Go module is
            provided by a Bazel module, this comes from
            _bazel_go_mod_info.repo_name.
        version: the selected version, including the 'v' prefix. For replaced
            modules, this is the replacement version. May be omitted
            for replaced modules with directory replacements or path overrides.
        pre_replace_version: the version Go selected for importpath before
            applying replace directives, including the 'v' prefix. This is
            what require directives and go_deps.module tags are compared
            against. None for modules provided by Bazel modules.
        sum: the cryptographic sum from go.sum, or from facts or a download
            by _find_missing_sums. For replaced modules, this is the sum of
            the replacement. May be omitted for replaced modules with
            directory replacements or various overrides. Also omitted for
            modules that are in the build list but are probably not needed to
            build packages in the root modules (no sum at any version in any
            go.sum), and for modules whose download failed.
        replace_path: Go module path of a versioned replacement. For example,
            in 'replace example.com/a => example.com/b v1.0.0', this is
            'example.com/b'.
        local_path: directory path of a directory replacement, from a
            replace directive or a go_deps.module tag's local_path attribute.
        go_mod_label: Label for the go.mod file, if provided by a Bazel module.
        need_go_mod: whether 'go list -m' needed to download this module's
            .mod file for version selection.

    Returns:
        A _go_module_info struct containing the arguments as fields.
    """
    return struct(
        importpath = importpath,
        repo_name = repo_name,
        version = version,
        pre_replace_version = pre_replace_version,
        sum = sum,
        replace_path = replace_path,
        local_path = local_path,
        go_mod_label = go_mod_label,
        need_go_mod = need_go_mod,
    )

def _bazel_go_mod_info(
        *,
        importpath,
        go_mod_label,
        repo_name,
        bazel_dep_name,
        bazel_dep_version,
        is_root,
        from_go_work,
        tool_importpaths):
    """
    Tracks information about a Go module provided by a Bazel module

    Args:
        importpath: the Go module path from the go.mod file
        go_mod_label: label for the module's go.mod file
        repo_name: name used to generate labels pointing to this module's repo.
            For the root module, this is the module name. For other modules,
            this is the canonical name (like "gazelle+").
        bazel_dep_name: the name of the Bazel module (not the apparent name).
        bazel_dep_version: the version of the Bazel module (lacking a 'v'
            prefix, like Go modules have).
        is_root: True for the root module OR for a module loading an isolated
            instance of go_deps.
        from_go_work: True if this go.mod was registered via
            go_deps.from_file(go_work = ...).
        tool_importpaths: list of package paths from 'tool' directives in
            a go.mod file in the root Bazel module or isolate. Empty for
            modules where is_root is False.

    Returns:
        a _bazel_go_mod_struct containing the arguments as fields
    """
    return struct(
        importpath = importpath,
        go_mod_label = go_mod_label,
        repo_name = repo_name,
        bazel_dep_name = bazel_dep_name,
        bazel_dep_version = bazel_dep_version,
        is_root = is_root,
        from_go_work = from_go_work,
        tool_importpaths = tool_importpaths,
    )

def _go_require_info(
        *,
        importpath,
        version,
        indirect = False,
        is_dev_dependency = False,
        from_root = False):
    """Tracks a version constraint, from a go.mod require directive or go_deps.module tag"""
    return struct(
        importpath = importpath,
        version = version,
        indirect = indirect,
        is_dev_dependency = is_dev_dependency,
        from_root = from_root,
    )

def _get_root_required_mods(required_mods):
    """
    Builds an index of Go modules required by the root Bazel module

    Args:
        required_mods: a list of _go_require_info structs for Go modules
            required via go_deps.module tags or go.mod files referenced by
            go_deps.from_file tags, as returned by _create_workspace_from_tags.

    Returns:
        A dict mapping Go module import paths to _go_require_info structs.
        Only requirements with 'from_root = True' are considered from the
        input list. If the same module is required at multiple versions, the
        highest version is returned.
    """
    root_required_mods = {}
    for r in required_mods:
        if not r.from_root:
            continue
        if r.importpath not in root_required_mods:
            root_required_mods[r.importpath] = r
        else:
            prev = root_required_mods[r.importpath]
            root_required_mods[r.importpath] = _go_require_info(
                importpath = r.importpath,
                version = semver.max(prev.version, r.version),
                indirect = prev.indirect and r.indirect,
                is_dev_dependency = prev.is_dev_dependency and r.is_dev_dependency,
                from_root = True,
            )
    return root_required_mods

def _repo_name(importpath):
    path_segments = importpath.split("/")
    segments = reversed(path_segments[0].split(".")) + path_segments[1:]
    candidate_name = "_".join(segments).replace("-", "_")
    return "".join([c.lower() if c.isalnum() else "_" for c in candidate_name.elems()])

def _get_repo_name(importpath, bazel_go_modules, module_overrides):
    """Returns the Bazel repo name for a Go module path.

    If a Go module is provided by a Bazel module (with go_deps.from_file),
    the repo name is taken from the go_mod label on that tag (best effort).
    Gazelle resolves the apparent name from module_name when loading repo config.

    If a module_override for the path specifies a non-empty repo_name, that
    value is used verbatim. Otherwise the name is derived from the import path
    via _repo_name. This allows the root module to break collisions between two
    modules whose import paths mangle to the same default repo name.

    Args:
        importpath: the Go module path
        bazel_go_modules: a dict mapping Go module path to _bazel_go_mod_info
            struct.
        module_overrides: map from Go module paths to go_deps.module_override tag.

    Returns:
        The repo name to use.
    """
    bazel_go_mod = bazel_go_modules.get(importpath)
    if bazel_go_mod:
        return bazel_go_mod.repo_name
    override = module_overrides.get(importpath)
    if override and getattr(override, "repo_name", ""):
        return override.repo_name
    return _repo_name(importpath)

def _module_acts_as_root(module_ctx, module):
    """
    Returns whether this is the Bazel root module or an isolated load of go_deps.

    Some functionality, like go.mod replace directives, is only available in
    a root or isolated module.
    """
    return module.is_root or getattr(module_ctx, "is_isolated", False)

def _get_only_tag(module_ctx, root_module, tag_name):
    """
    Returns the only tag with the given type from the root module or None.

    Fails with an error message if the module has multiple such tags.

    Args:
        module_ctx: the module context
        root_module: the root Bazel module or a module acting as root for
            isolated go_deps.
        tag_name: the string name of the tag, like "config".

    Returns:
        The tag, if there is only 1. None if there are 0.
    """
    tags = getattr(root_module.tags, tag_name, [])
    if len(tags) > 1:
        # Pass tags as arguments to fail instead of formatting them as strings.
        # The str and repr functions print nonsense for these, but the fail
        # builtin prints something informative.
        module_ctx.fail(
            "Multiple go_deps.{tag_name} tags defined in module {module_name}:".format(
                tag_name = tag_name,
                module_name = root_module.name,
            ),
            *[
                line
                for tag in tags
                for line in ["\n", tag]
            ]
        )
    return tags[0] if len(tags) == 1 else None

def _should_declare_go_repository(module_ctx, go_module):
    """
    Controls whether we declare go_repository

    In particular, we skip declarations for Go modules provided by Bazel modules.
    Isolated go_deps instances also skip shared repos declared by the non-isolated
    instance.
    """
    if getattr(module_ctx, "is_isolated", False) and go_module.importpath in _SHARED_REPOS:
        return False
    return go_module.go_mod_label == None and (
        go_module.version != None or
        go_module.local_path != None
    )

def _get_checks_reporter(module_ctx, root_module):
    """Returns a function for reporting problems, depending on the error level

    Args:
        module_ctx: the module context.
        root_module: the root Bazel module, or None if the root module does
            not use go_deps.
    """
    OFF, WARNING, ERROR = 0, 1, 2
    LEVEL = {
        "off": OFF,
        "warning": WARNING,
        "error": ERROR,
    }
    if not root_module:
        # Warnings wouldn't be actionable if the root doesn't use gazelle.
        return lambda *args, **kwargs: None
    checks_level = WARNING
    if len(root_module.tags.config) > 0:
        config_tag = root_module.tags.config[0]
        if config_tag.check_direct_dependencies:
            # The deprecated attribute takes the place of checks when set, so
            # that an explicit "off" still silences the checks.
            module_ctx.print('go_deps.config(check_direct_dependencies = "{level}") is deprecated, use go_deps.config(checks = "{level}") instead.'.format(
                level = config_tag.check_direct_dependencies,
            ))
            checks_level = LEVEL[config_tag.check_direct_dependencies]
        else:
            checks_level = LEVEL[config_tag.checks]
    from_file_level = OFF
    for tag in root_module.tags.from_file:
        if tag.fail_on_version_conflict:
            from_file_level = ERROR
    level = max(checks_level, from_file_level)
    if level == OFF:
        return lambda *args, **kwargs: None
    elif level == WARNING:
        return module_ctx.print
    else:
        return module_ctx.fail

def _process_overrides(module_ctx, module, override_type, overrides, additional_overrides = None):
    """
    Processes a given override type for a given module

    Checks for duplicates and conflicts, then inserts the override into the given map.

    Args:
        module_ctx: the module context
        module: the module containing overrides
        override_type: the tag name, for error messages
        overrides: a dict mapping Go module paths to tags
        additional_overrides: another dict of override tags that may conflict
    """
    _fail_on_non_root_overrides(module_ctx, module, override_type)
    for override_tag in getattr(module.tags, override_type):
        _fail_on_duplicate_overrides(module_ctx, override_tag.path, module.name, overrides)

        # Some overrides conflict with other overrides. These can be specified in the
        # additional_overrides dict. If the override is in the additional_overrides dict, then fail.
        if additional_overrides:
            _fail_on_duplicate_overrides(module_ctx, override_tag.path, module.name, additional_overrides)

        overrides[override_tag.path] = override_tag

def _gazelle_attributes_for_module(importpath, gazelle_overrides, gazelle_default_attributes):
    """Returns Gazelle settings for a Go module path.

    Priority, lowest to highest:
    1. go_repository defaults (build_file_generation = "auto", empty lists)
    2. default_gazelle_overrides.bzl path entries
    3. go_deps.gazelle_default_attributes tag
    4. go_deps.gazelle_override tag for this path

    A gazelle_override tag always sets build_file_generation, even when left at
    its tag default of "on".
    """
    directives = DEFAULT_DIRECTIVES_BY_PATH.get(importpath, [])
    build_file_generation = DEFAULT_BUILD_FILE_GENERATION_BY_PATH.get(importpath, "auto")
    build_extra_args = DEFAULT_BUILD_EXTRA_ARGS_BY_PATH.get(importpath, [])

    if gazelle_default_attributes:
        if gazelle_default_attributes.directives:
            directives = gazelle_default_attributes.directives
        if gazelle_default_attributes.build_extra_args:
            build_extra_args = gazelle_default_attributes.build_extra_args
        if gazelle_default_attributes.build_file_generation:
            build_file_generation = gazelle_default_attributes.build_file_generation

    per_module = gazelle_overrides.get(importpath)
    if per_module:
        if per_module.directives != _GAZELLE_DEFAULT_ATTRIBUTES.directives:
            directives = per_module.directives
        if per_module.build_extra_args != _GAZELLE_DEFAULT_ATTRIBUTES.build_extra_args:
            build_extra_args = per_module.build_extra_args
        build_file_generation = per_module.build_file_generation

    return struct(
        directives = directives,
        build_file_generation = build_file_generation,
        build_extra_args = build_extra_args,
    )

def _fail_on_non_root_overrides(module_ctx, module, tag_class):
    if _module_acts_as_root(module_ctx, module):
        return

    if getattr(module.tags, tag_class):
        module_ctx.fail("""\
Using the "go_deps.{tag_class}" tag in a non-root Bazel module is forbidden, \
but module "{module_name}" requests it.

If you need this override for a Bazel module that will be available in a public \
registry (such as the Bazel Central Registry), please file an issue at \
https://github.com/bazelbuild/bazel-gazelle/issues/new or submit a PR adding \
the required directives to the "default_gazelle_overrides.bzl" file at \
https://github.com/bazel-contrib/bazel-gazelle/tree/master/internal/bzlmod/default_gazelle_overrides.bzl.
""".format(
            tag_class = tag_class,
            module_name = module.name,
        ))

def _check_directives(module_ctx, directives):
    """Fails for directives that Gazelle would ignore as plain comments in a BUILD file"""
    for directive in directives:
        if directive.startswith("gazelle:") and " " in directive and not directive[len("gazelle:"):][0].isspace():
            continue
        module_ctx.fail("Invalid Gazelle directive: \"{}\". Gazelle directives must be of the form \"gazelle:key value\".".format(directive))

def _fail_on_duplicate_overrides(module_ctx, path, module_name, overrides):
    if path in overrides:
        module_ctx.fail("Multiple overrides defined for Go module path \"{}\" in module \"{}\".".format(path, module_name))

def _fail_on_bazel_module_overrides(module_ctx, override_keys, bazel_go_modules, override_name):
    for path in override_keys:
        bazel_go_mod = bazel_go_modules.get(path)
        if bazel_go_mod and not bazel_go_mod.is_root:
            module_ctx.fail("""\
Go module {path} is provided by Bazel module "{bazel_dep_name}", so go_deps.{override_name} has no effect on it.
To use different sources for the module, override the Bazel module in MODULE.bazel instead, \
for example with local_path_override or single_version_override.
""".format(
                path = path,
                bazel_dep_name = bazel_go_mod.bazel_dep_name,
                override_name = override_name,
            ))

def _fail_on_unmatched_overrides(module_ctx, override_keys, resolutions, override_name):
    unmatched_overrides = [path for path in override_keys if path not in resolutions]
    if unmatched_overrides:
        module_ctx.fail("Some {} did not target a Go module with a matching path: {}".format(
            override_name,
            ", ".join(unmatched_overrides),
        ))

def _get_patch_args(archive_override):
    return ["-p{}".format(archive_override.patch_strip)] if archive_override.patch_strip else []

def _resolve_local_path(module_ctx, local_path):
    """
    Returns an absolute path for a go_deps.module.local_path attribute

    Relative paths are resolved from the root Bazel module's directory, like
    relative paths in replace directives are resolved from the go.mod file's
    directory.
    """
    if paths.is_absolute(local_path):
        return paths.normalize(local_path)
    root_dir = path_str(module_ctx.path(Label("@@//:MODULE.bazel")).dirname)
    return paths.normalize(paths.join(root_dir, local_path))

def _modfile_token(s):
    """
    Quotes a string if needed so that it is a single token in go.mod or go.work

    Go's modfile package splits directive arguments on whitespace, so paths
    containing spaces or other special characters must be quoted. This
    follows modfile.MustQuote; json.encode produces a string literal that
    Go's strconv.Unquote accepts.
    """
    if s == "" or "//" in s or "/*" in s:
        return json.encode(s)
    for c in s.elems():
        if c in " \"'`" or c < " " or c == "\177":
            return json.encode(s)
    return s

def _local_replace_path(dir_path):
    """Formats a workspace directory path for a go.mod replace directive.

    Go only treats a replacement as a directory if it starts with "./" or
    "../" or is absolute, which includes Windows paths like "C:/...".
    """
    if dir_path.startswith("./") or dir_path.startswith("../") or paths.is_absolute(dir_path):
        return _modfile_token(dir_path)
    return _modfile_token("./" + dir_path)

def _create_workspace_from_tags(module_ctx, go_version_str, should_write_files):
    """
    Create a scratch go.work workspace based on go_deps tags.

    This expresses constraints so that we can use 'go list -m' for version
    selection. This is for version selection only; we apply archive_override
    and other tags later.

    - For each 'from_file(go_mod = ...)' tag, we reference the module with a
      'use' directive. If the tag is outside the root Bazel module, we make
      a copy of the go.mod file first, dropping 'replace' and 'exclude'
      directives.
    - For each 'from_file(go_work = ...)' tag, we parse the file and visit
      the go.mod file of each 'use' directive as above. Use paths must be
      relative and stay within the Bazel module. We only copy 'replace'
      directives if the tag is from the root Bazel module.
    - For each 'module' tag, we add a 'require' directive to a dummy go.mod
      file, referenced from our go.work file with 'use .'. If the tag sets
      local_path, we also add a 'replace' directive pointing at that directory,
      so that 'go list -m' reads its go.mod file instead of downloading the
      required version.
    - For each version of a Go module required by any go.mod file or module
      tag, if the module is provided by a Bazel module (via from_file), we
      add a 'replace' directive to the dummy go.mod file pointing at that
      module's workspace directory. Without it, 'go list -m' would download
      the required version from the module proxy to load its go.mod file,
      which fails for private modules and requires network access for
      public ones. We skip modules replaced by the root Bazel module's own
      go.mod or go.work files, since Go rejects conflicting replacements.

    Args:
        module_ctx: the module context.
        go_version_str: the version of the Go toolchain, as returned by
            _go_version. Used in go directives in the synthetic workspace.
        should_write_files: whether to actually write .work, .mod, and .sum
            files in the synthetic workspace. These are only needed by
            'go list -m'.

    Returns:
        - bazel_go_modules: a dict mapping Go module path to _bazel_go_mod_info
          struct.
        - required_mods: a list of _go_require_info structs for Go modules
          required via go_deps.module tags or go.mod files referenced by
          go_deps.from_file tags. May contain duplicate entries since the same
          module can be required from multiple places.
        - replacements: a dict mapping (importpath, version) pairs to either
          (importpath, version) or (directory, None) Go module replacements.
          If the version in the key is omitted, the replacement applies to
          all versions. Only replacements in the root Bazel module are
          considered.
        - sums: a dict mapping (Go module path, version) tuples to
          go_sum_info structs for module content sums from go.sum and
          go.work.sum files and go_deps.module tags.
    """

    go_version = _parse_go_version(go_version_str)

    go_work_lines = [
        "go {}".format(go_version_str),
        "use .",
    ]
    go_mod_lines = [
        "module go_deps_module_tags",
        "go {}".format(go_version_str),
    ]
    go_sum_lines = []
    go_work_sum_lines = []

    bazel_go_modules = {}
    bazel_go_module_dirs = {}  # Go module path => directory in synthetic workspace
    required_mods = []
    module_tag_requires = {}  # Go module path => go_deps.module tag with highest version
    replacements = {}  # (importpath, version or None) => (path or dir, version or None)
    module_tag_local_path_dirs = {}  # Go module path => absolute directory from go_deps.module.local_path
    sums = {}  # (Go module path, version) => go_sum_info for module content

    for module in module_ctx.modules:
        module_tag_paths = {}
        for tag in module.tags.module:
            if tag.path in module_tag_paths:
                module_ctx.fail("Multiple go_deps.module tags defined for Go module path \"{}\" in module \"{}\".".format(tag.path, module.name))
                return None
            module_tag_paths[tag.path] = True
            from_root = _module_acts_as_root(module_ctx, module)
            if not from_root and tag.local_path:
                module_ctx.fail("{}: go_deps.module.local_path is only allowed in the root Bazel module".format(tag.path))
                return None
            existing = module_tag_requires.get(tag.path)
            if existing == None or semver.to_comparable(_normalize_version(tag.version)) > semver.to_comparable(_normalize_version(existing.version)):
                module_tag_requires[tag.path] = tag
            required_mods.append(_go_require_info(
                importpath = tag.path,
                version = _canonical_module_version(tag.version),
                indirect = tag.indirect,
                is_dev_dependency = module_ctx.is_dev_dependency(tag),
                from_root = from_root,
            ))
            if from_root and tag.local_path:
                module_tag_local_path_dirs[tag.path] = _resolve_local_path(module_ctx, tag.local_path)

        def visit_go_mod(go_mod_label, is_dev_dependency, from_go_work = False):
            if go_mod_label.name != "go.mod":
                # The synthetic go.work references the file's directory, where
                # Go only reads go.mod.
                module_ctx.fail("go_deps.from_file requires a 'go.mod' file, not '{}'".format(go_mod_label))
                return
            go_mod_path = module_ctx.path(go_mod_label)
            go_sum_path = go_mod_path.dirname.get_child("go.sum")
            go_sum_content = None
            watch(module_ctx, go_sum_path)
            if go_sum_path.exists:
                go_sum_content = module_ctx.read(go_sum_path)
                go_sum_label = Label(str(go_mod_label)[:-len(".mod")] + ".sum")
                add_sums(module_ctx, sums, parse_go_sum(go_sum_content, go_sum_label))
                if module_ctx.failed():
                    return
            go_mod = parse_go_mod(module_ctx, go_mod_path)

            # Go would assume 1.16 if there is no go directive, but any go.mod
            # file written by a reasonably recent version of Go has one.
            go_mod_version_str = go_mod.go
            if not go_mod_version_str:
                module_ctx.fail("{}: go.mod file has no go directive. Add one with 'go mod edit -go=<version>'.".format(go_mod_label))
                return

            # 'go list -m' would fail if a go.mod file requires a newer
            # version of Go, so only check when it will run.
            go_mod_version = _parse_go_version(go_mod_version_str)
            if should_write_files and go_mod_version > go_version:
                module_ctx.fail("""\
In {go_mod_label}, go version is {go_mod_version}, but Bazel is using {go_version}.
To correct this:
    1. Upgrade the Bazel Go version in MODULE.bazel:

        go_sdk = use_extension("@rules_go//go:extensions.bzl", "go_sdk")
        go_sdk.download(version = "{go_mod_version}")

    2. Or downgrade the Go module version to {go_version}.
""".format(
                    go_version = go_version_str,
                    go_mod_label = go_mod_label,
                    go_mod_version = go_mod_version_str,
                ))
                return
            if _module_acts_as_root(module_ctx, module):
                tool_importpaths = [tool.path for tool in go_mod.tool]
            else:
                tool_importpaths = []
            acts_as_root = _module_acts_as_root(module_ctx, module)
            info = _bazel_go_mod_info(
                importpath = go_mod.module.path,
                go_mod_label = go_mod_label,
                repo_name = go_mod_label.repo_name,
                bazel_dep_name = module.name,
                bazel_dep_version = module.version,
                is_root = acts_as_root,
                from_go_work = from_go_work,
                tool_importpaths = tool_importpaths,
            )
            bazel_go_modules[info.importpath] = info
            for r in go_mod.require:
                required_mods.append(_go_require_info(
                    importpath = r.path,
                    version = r.version,
                    indirect = r.indirect,
                    is_dev_dependency = is_dev_dependency,
                    from_root = acts_as_root,
                ))
            if acts_as_root:
                # We can use 'replace' and 'exclude' directives in go.mod files from
                # the Bazel root module without modification.
                bazel_go_module_dirs[info.importpath] = path_str(go_mod_path.dirname)
                go_work_lines.append("use {}".format(_modfile_token(path_str(go_mod_path.dirname))))
                replacements.update({
                    (r.old.path, r.old.version): (r.new.path, r.new.version)
                    for r in _fix_replace_paths(go_mod_path, go_mod.replace)
                })
            else:
                # We want to ignore 'replace' and 'exclude' directives from go.mod
                # files outside the root module. We need to parse, modify, and copy
                # the file.
                copied_go_mod_path = module_ctx.path(paths.join("mod", module.name, _label_to_rel(go_mod_label)))
                if should_write_files:
                    module_ctx.file(copied_go_mod_path, _format_go_mod_without_replace_or_exclude(go_mod))
                    if go_sum_content != None:
                        copied_go_sum_path = copied_go_mod_path.dirname.get_child("go.sum")
                        module_ctx.file(copied_go_sum_path, go_sum_content)
                bazel_go_module_dirs[info.importpath] = path_str(copied_go_mod_path.dirname)
                go_work_lines.append("use {}".format(_modfile_token(path_str(copied_go_mod_path.dirname))))

        if len(module.tags.from_file) > 1:
            module_ctx.fail("in {}, multiple go_deps.from_file tags were declared. Use a single go.work file if you need multiple modules.".format(module.name))
            return None
        for tag in module.tags.from_file:
            if bool(tag.go_work) == bool(tag.go_mod):
                module_ctx.fail("in {}, go_deps.from_file tag must have either go_work or go_mod attribute, but not both.".format(module.name))
                return None
            is_dev_dependency = module_ctx.is_dev_dependency(tag)
            if tag.go_mod:
                visit_go_mod(tag.go_mod, is_dev_dependency)
            else:
                # go.work
                go_work_path = module_ctx.path(tag.go_work)
                go_work = parse_go_work(module_ctx, go_work_path)

                for u in go_work.use:
                    # Go resolves relative use paths (including bare paths
                    # like "foo") from the go.work file's directory. The
                    # go.mod file must be within the Bazel module so that we
                    # can reference it with a label.
                    disk_path = u.disk_path
                    if paths.is_absolute(disk_path):
                        module_ctx.fail("in {}, use directive '{}' is an absolute path, which is not supported. Use a path relative to the go.work file within the Bazel module.".format(tag.go_work, disk_path))
                        return None
                    go_mod_package = paths.normalize(paths.join(tag.go_work.package, disk_path))
                    if go_mod_package == ".":
                        go_mod_package = ""
                    if go_mod_package == ".." or go_mod_package.startswith("../"):
                        module_ctx.fail("in {}, use directive '{}' points outside the Bazel module, which is not supported.".format(tag.go_work, disk_path))
                        return None
                    go_mod_label = Label("@@{}//{}:go.mod".format(tag.go_work.repo_name, go_mod_package))
                    visit_go_mod(go_mod_label, is_dev_dependency, from_go_work = True)

                if _module_acts_as_root(module_ctx, module):
                    go_work_replace = _fix_replace_paths(go_work_path, go_work.replace)
                    replacements.update({
                        (r.old.path, r.old.version): (r.new.path, r.new.version)
                        for r in go_work_replace
                    })
                    go_work_lines.extend([_format_replace(r) for r in go_work_replace])

                # Go keeps the workspace's checksums in <go.work file>.sum,
                # so go.work.sum for the default name.
                orig_go_sum_path = go_work_path.dirname.get_child(go_work_path.basename + ".sum")
                watch(module_ctx, orig_go_sum_path)
                if orig_go_sum_path.exists:
                    go_work_sum_content = module_ctx.read(orig_go_sum_path)
                    go_work_sum_lines.append(go_work_sum_content.strip())
                    go_work_sum_label = Label("@@{}//{}:{}.sum".format(tag.go_work.repo_name, tag.go_work.package, tag.go_work.name))
                    add_sums(module_ctx, sums, parse_go_sum(go_work_sum_content, go_work_sum_label))
                    if module_ctx.failed():
                        return None

    for tag in module_tag_requires.values():
        version = _canonical_module_version(tag.version)
        go_mod_lines.append("require {} {}".format(tag.path, version))
        if tag.sum:
            go_sum_lines.append("{} {} {}".format(tag.path, version, tag.sum))
            add_sums(module_ctx, sums, [((tag.path, version), go_sum_info(sum = tag.sum))])
            if module_ctx.failed():
                return None

    for path, dir_path in bazel_go_module_dirs.items():
        if (path, None) in replacements:
            continue
        go_mod_lines.append("replace {} => {}".format(path, _local_replace_path(dir_path)))

    for path, dir_path in module_tag_local_path_dirs.items():
        if path in bazel_go_module_dirs:
            # Reported by _check_for_version_conflict. The Bazel module's
            # directory takes precedence, since that's what gets built.
            continue
        if (path, None) in replacements:
            module_ctx.fail("{}: Go module has a local path set by both go_deps.module.local_path and a replace directive in the root module".format(path))
            return None
        go_mod_lines.append("replace {} => {}".format(path, _local_replace_path(dir_path)))
        replacements[(path, None)] = (dir_path, None)

    if should_write_files:
        module_ctx.file("go.work", "\n".join(go_work_lines))
        module_ctx.file("go.mod", "\n".join(go_mod_lines))
        module_ctx.file("go.sum", "\n".join(go_sum_lines))
    if go_work_sum_lines:
        module_ctx.file("go.work.sum", "\n".join(go_work_sum_lines))

    return bazel_go_modules, required_mods, replacements, sums

def _fix_replace_paths(go_mod_path, replace):
    """
    Makes relative replacement paths usable in another directory

    Works with either go.mod or go.work. Directory replacements are resolved
    relative to the file containing the directive before being stored or used
    in the synthetic workspace.

    Args:
        go_mod_path: path to the go.mod or go.work file containing the replace.
        replace: list of replace directives from parse_go_mod or
            parse_go_work.

    Returns:
        A list of replace directives with absolute directory paths.
    """
    fixed = []
    for r in replace:
        if r.new.version == None and not paths.is_absolute(r.new.path):
            r = struct(
                old = r.old,
                new = struct(
                    path = paths.normalize(paths.join(path_str(go_mod_path.dirname), r.new.path)),
                    version = None,
                ),
            )
        fixed.append(r)
    return fixed

def _format_go_mod_without_replace_or_exclude(go_mod):
    """Formats a go.mod file parsed by parse_go_mod, dropping replace and exclude directives"""
    lines = [
        "module {}".format(go_mod.module.path),
        "go {}".format(go_mod.go),
    ]
    lines.extend([
        "require {} {}{}".format(r.path, r.version, " //indirect" if r.indirect else "")
        for r in go_mod.require
    ])
    return "\n".join(lines)

def _format_replace(r):
    """Formats a replace directive parsed by parse_go_mod or parse_go_work"""

    # Only the new path may be a file system path that needs quoting. Module
    # paths and versions can't contain spaces, quotes, or comment markers.
    return "replace {}{} => {}{}".format(
        r.old.path,
        " " + r.old.version if r.old.version != None else "",
        _modfile_token(r.new.path),
        " " + r.new.version if r.new.version != None else "",
    )

def _label_to_rel(label):
    return label.package + "/" + label.name if label.package else label.name

def _index_tool_targets(module_ctx, bazel_go_modules, root_required_mods, module_overrides):
    """
    Builds a map of tool targets and lists of directly required modules

    A tool target is declared with a 'tool' directive in a go.mod file
    from the root Bazel module. These targets may be run with
    'bazel run @rules_go//go -- tool <name>' where <name> is the last
    component of the tool's import path, ignoring major version suffixes.
    We build a map to write to @bazel_gazelle_go_repository_config so that
    @rules_go//go knows which target to run.

    A Go module is directly required by the root Bazel module if any of
    these conditions are true:

    - It was declared with go_deps.module in the root Bazel module.
    - Its 'require' directive in a go.mod file in the root Bazel module
      lacks an '// indirect' comment.
    - It provides a package named by a 'tool' directive. (We assume the longest
      matching module path provides this, but we don't know for sure.)

    We track direct requirements so that 'bazel mod tidy' can update
    'use_repo(go_deps, ...)' automatically.

    Args:
        module_ctx: the module context.
        bazel_go_modules: dict mapping Go module paths to _bazel_go_mod_info
            structs, returned by _create_workspace_from_tags.
        root_required_mods: dict mapping Go module paths to _go_require_info
            structs, returned by _create_workspace_from_tags.
        module_overrides: list of module_override tags from the root Bazel
            module, used to infer repo names for modules providing tools.

    Returns:
        - tool_targets: a dict mapping Go package paths to Bazel label strings.
        - direct_deps: a list of go_repository repo names of direct non-dev
             dependencies.
        - direct_dev_deps: a list of go_repository repo names of direct dev
             dependencies (declared when go_deps was loaded with
             'is_dev_dependency = True').
    """
    module_label_prefixes = {
        path: struct(
            repo_name = _get_repo_name(path, bazel_go_modules, module_overrides),
            package = mod.go_mod_label.package,
        )
        for path, mod in bazel_go_modules.items()
    } | {
        path: struct(repo_name = _get_repo_name(path, bazel_go_modules, module_overrides), package = "")
        for path in root_required_mods.keys()
        # Bazel modules may provide Go modules in subdirectories (like
        # Gazelle's v2/go.mod); keep their package instead of overwriting it.
        if path not in bazel_go_modules
    }

    tool_targets = {}  # tool import path => Bazel label string
    is_direct = {}  # module path => True
    for mod in bazel_go_modules.values():
        if not mod.is_root:
            continue
        for tool in mod.tool_importpaths:
            tool_target = None
            for tool_prefix in _path_prefixes(tool):
                label_prefix = module_label_prefixes.get(tool_prefix)
                if not label_prefix:
                    continue
                if tool_prefix in bazel_go_modules:
                    # The label is evaluated in the config repo, which can't
                    # see other Bazel modules by their apparent names, so use
                    # the canonical repo name (empty for the root module).
                    repo = "@@" + bazel_go_modules[tool_prefix].go_mod_label.repo_name
                else:
                    # go_repository repos are visible by their apparent names
                    # from the config repo, since the same extension declares
                    # them.
                    repo = "@" + label_prefix.repo_name

                # Gazelle names the go_binary after the last element of the
                # import path, even if it is a major version suffix like "v2".
                # The tool is invoked by the name before the suffix.
                target_name = paths.basename(tool)
                if tool == tool_prefix:
                    # package at Go module root
                    tool_target = "{}//{}:{}".format(
                        repo,
                        label_prefix.package,
                        target_name,
                    )
                else:
                    # package in subdirectory within Go module
                    tool_suffix = tool[len(tool_prefix) + 1:]
                    if label_prefix.package == "":
                        # Go module in repo root
                        tool_target = "{}//{}:{}".format(
                            repo,
                            tool_suffix,
                            target_name,
                        )
                    else:
                        # Go module in repo subdirectory
                        tool_target = "{}//{}/{}:{}".format(
                            repo,
                            label_prefix.package,
                            tool_suffix,
                            target_name,
                        )
                if tool_prefix not in bazel_go_modules:
                    is_direct[tool_prefix] = True
                break
            if not tool_target:
                module_ctx.fail("Go tool {} declared in {} is not provided by any known module".format(tool, str(mod.go_mod_label)))
                return None
            tool_targets[_tool_name(tool)] = tool_target

    for mod in root_required_mods.values():
        if mod.importpath not in bazel_go_modules and not mod.indirect:
            is_direct[mod.importpath] = True

    direct_deps = [
        module_label_prefixes[path].repo_name
        for path in is_direct
        if not root_required_mods[path].is_dev_dependency
    ]
    direct_dev_deps = [
        module_label_prefixes[path].repo_name
        for path in is_direct
        if root_required_mods[path].is_dev_dependency
    ]

    return tool_targets, direct_deps, direct_dev_deps

def _path_prefixes(path):
    """
    Returns a list of element prefixes of path, longest first

    For example, if given "example.com/a/b", returns
    ["example.com/a/b", "example.com/a", "example.com"],
    """
    elems = path.split("/")
    prefixes = [path]
    for elem in reversed(elems)[:-1]:
        path = path[:-len(elem) - 1]
        prefixes.append(path)
    return prefixes

def _tool_name(path):
    """
    Returns the name by which a tool can be invoked

    Args:
        path: an import path from a go.mod tool directive, like "example.com/cmd/foo"

    Returns:
        The name to pass to 'bazel run @rules_go//go -- tool <name>', like foo.
    """
    name = paths.basename(path)
    if name != path and name.startswith("v") and name[1:].isdigit():
        # major version suffix
        return paths.basename(paths.dirname(path))
    else:
        return name

def _file_url(dir_path):
    """Formats an absolute directory path as a file:// URL for GOPROXY"""
    url_path = path_str(dir_path).replace("\\", "/")

    # The go tool unescapes the path, so escape the characters that would
    # otherwise change its meaning. '%' must be escaped first.
    for char, escaped in [("%", "%25"), ("#", "%23"), ("?", "%3F"), (" ", "%20")]:
        url_path = url_path.replace(char, escaped)

    # A Windows path like C:/dir needs a third slash: file:///C:/dir.
    return "file:///" + url_path.lstrip("/")

def _select_module_versions_slow_correct(
        module_ctx,
        go_tool,
        go_env,
        bazel_go_modules,
        module_overrides):
    """
    Runs 'go list -m' to decide what versions of Go modules to use.

    We run the actual 'go list -m' command because simulating Go's module logic
    in Starlark is surprisingly difficult. This may download .mod files into
    go_repository_cache and verify sums, but it won't download module .zip
    files. Respects configuration set by go_deps.config.

    Runs in the synthetic workspace created by _create_workspace_from_tags.

    Args:
        module_ctx: the module context.
        go_tool: path to the go tool, needed for 'go list -m -json all'.
        go_env: the environment to run the go tool with.
        bazel_go_modules: a dict mapping Go module path to _bazel_go_mod_info
            struct.
        module_overrides: list of module_override tags from the root Bazel
            module, used to infer repo names for modules providing tools.

    Returns:
        A dict mapping Go module paths to _go_module_info structs.
    """

    list_result = env_execute(module_ctx, [go_tool, "list", "-m", "-json", "all"], go_env)
    if list_result.return_code:
        module_ctx.fail("selecting Go module versions:\n{}".format(list_result.stderr))
        return None

    parsed_list_results = _decode_json_stream(list_result.stdout)
    go_modules = {}
    for m in parsed_list_results:
        importpath = m["Path"]
        if m.get("Main") and importpath not in bazel_go_modules:
            # The synthetic go_deps_module_tags module holding the
            # go_deps.module requirements. It is not a real Go module and
            # must not be indexed for Gazelle.
            continue
        if "Replace" in m:
            if "Version" in m["Replace"]:
                replace_path = m["Replace"]["Path"]
                version = m["Replace"]["Version"]

                # Like for other modules, the sum may be missing if no
                # package of the module is needed. _check_for_version_conflict
                # reports this for modules the root module requires.
                sum = m["Replace"].get("Sum")
                local_path = None
            else:
                replace_path = None
                version = None
                sum = None
                local_path = m["Replace"]["Dir"]
        else:
            version = m.get("Version")
            sum = m.get("Sum")
            replace_path = None
            local_path = None
        go_modules[importpath] = _go_module_info(
            importpath = importpath,
            version = version,
            pre_replace_version = m.get("Version"),
            sum = sum,
            replace_path = replace_path,
            local_path = local_path,
            repo_name = _get_repo_name(importpath, bazel_go_modules, module_overrides),
            go_mod_label = bazel_go_modules[importpath].go_mod_label if importpath in bazel_go_modules else None,
            need_go_mod = bool(m.get("GoModSum", "")),
        )
    return go_modules

def _select_module_versions_fast_imprecise(
        bazel_go_modules,
        required_mods,
        sums,
        replacements,
        module_overrides):
    """
    Decides what versions of Go modules to use with a simple Starlark algorithm

    Args:
        bazel_go_modules: a dict mapping Go module path to _bazel_go_mod_info
            struct.
        required_mods: a list of _go_require_info structs for Go modules
            required via go_deps.module tags or go.mod files referenced by
            go_deps.from_file tags.
        sums: a dict mapping (Go module path, version) tuples to
            go_sum_info structs for module content sums from go.sum and
            go.work.sum files and go_deps.module tags.
        replacements: a dict mapping (importpath, version) pairs to either
            (importpath, version) or (directory, None) Go module replacements.
            If the version in the key is omitted, the replacement applies to
            all versions.
        module_overrides: list of module_override tags from the root Bazel
            module, used to infer repo names for modules providing tools.

    Returns:
        A dict mapping Go module paths to _go_module_info structs.
    """
    highest_versions = {}
    for r in required_mods:
        prev_version = highest_versions.get(r.importpath)
        highest_versions[r.importpath] = semver.max(prev_version, r.version) if prev_version else r.version

    go_modules = {}
    for m in bazel_go_modules.values():
        go_modules[m.importpath] = _go_module_info(
            importpath = m.importpath,
            repo_name = m.repo_name,
            go_mod_label = m.go_mod_label,
        )
    for importpath, pre_replace_version in highest_versions.items():
        if importpath in go_modules:
            continue
        if (importpath, pre_replace_version) in replacements:
            repl = replacements[(importpath, pre_replace_version)]
        else:
            repl = replacements.get((importpath, None))
        if not repl:
            version = pre_replace_version
            replace_path = None
            local_path = None
            sum_info = sums.get((importpath, version))
        elif repl[1]:
            replace_path, version = repl
            local_path = None
            sum_info = sums.get((replace_path, version))
        else:
            version = None
            replace_path = None
            local_path = repl[0]
            sum_info = None
        go_modules[importpath] = _go_module_info(
            importpath = importpath,
            repo_name = _get_repo_name(importpath, bazel_go_modules, module_overrides),
            version = version,
            pre_replace_version = pre_replace_version,
            sum = sum_info.sum if sum_info else None,
            replace_path = replace_path,
            local_path = local_path,
        )
    return go_modules

def _find_missing_sums(
        module_ctx,
        go_tool,
        go_env,
        go_modules,
        sums,
        archive_overrides):
    """
    Download modules to find missing sums for selected Go module versions

    Suppose Bazel modules and A and B both depend on Go module C via go.mod.

    - A requires C v1.0.0 and has a sum in go.sum for its content.
    - B requires C v1.1.0 and DOES NOT have a sum for its content.

    Go selects C v1.1.0. In a pure go.work project, since the sum is not present
    in any go.sum file, Go would download the module and store its sum in
    go.work.sum.

    This function mimics that behavior: we run 'go mod download' for selected
    module versions that lack sums. We persist these sums in module facts
    so there's no need to fetch them again in the future. go_repository uses
    the same module cache, so there's no need to download modules more than
    once.

    The download is best effort: if it fails, the go_repository is declared
    without a sum, and it reports an error if it's actually needed. We only
    attempt a download if some go.sum file has a sum for a version of the module
    that is not the selected version. We don't attempt to download modules
    with no sums at all.

    Args:
        module_ctx: the module context.
        go_tool: path to the go tool.
        go_env: the environment to run the go tool with.
        go_modules: a dict mapping Go module paths to _go_module_info structs,
            returned by _select_module_versions. Not modified.
        sums: a dict mapping (Go module path, version) tuples to go_sum_info
            structs, returned by _create_workspace_from_tags.
        archive_overrides: a dict mapping Go module paths to archive_override
            tags. These modules don't need a sum.

    Returns:
        - go_modules: a copy of the go_modules argument, with sums filled in.
        - sum_facts: a dict mapping (path, version) tuples to sums that should
          be stored in module facts.
    """
    go_modules = dict(go_modules)
    summed_paths = {path: None for path, _ in sums}
    sum_facts = read_module_sum_facts(module_ctx)
    sum_facts_keys_used = {}
    to_download = {}  # (download_path, version) => list of importpaths
    for go_module in go_modules.values():
        if (go_module.sum != None or
            go_module.version == None or
            go_module.local_path != None or
            go_module.go_mod_label != None or
            go_module.importpath in archive_overrides):
            # sum known or not needed
            continue
        download_path = go_module.replace_path or go_module.importpath
        key = (download_path, go_module.version)

        if key in sums:
            # Sum was present in a go.sum or go.work.sum, but 'go list -m'
            # didn't report it. This is a fallback, but should be unreachable.
            go_modules[go_module.importpath] = _with_sum(go_module, sums[key].sum)
        elif key in sum_facts:
            # Sum fetched by a previous run of this function, stored in facts.
            go_modules[go_module.importpath] = _with_sum(go_module, sum_facts[key])
            sum_facts_keys_used[key] = None
        elif download_path in summed_paths:
            # Sum unknown, need to download.
            to_download.setdefault(key, []).append(go_module.importpath)

    # Drop sum_facts we didn't use.
    if len(sum_facts_keys_used) < len(sum_facts):
        sum_facts = {k: v for k, v in sum_facts.items() if k in sum_facts_keys_used}

    if to_download:
        # Run 'go mod download' in a separate empty module so that we don't need
        # to worry about 'replace' directives: we want to download the
        # replacements, not the originally required modules.
        module_ctx.file("download/go.mod", "module go_deps_download\n")
        download_args = ["{}@{}".format(*key) for key in to_download]
        result = env_execute(
            module_ctx,
            [go_tool, "mod", "download", "-json", "--"] + download_args,
            go_env | {"GOWORK": "off"},
            working_directory = "download",
        )
        for m in _decode_json_stream(result.stdout):
            key = (m.get("Path"), m.get("Version"))
            if "Error" in m or "Sum" not in m or key not in to_download:
                continue
            for importpath in to_download[key]:
                go_modules[importpath] = _with_sum(go_modules[importpath], m["Sum"])
                sum_facts[key] = m["Sum"]

    return go_modules, sum_facts

def _with_sum(info, sum):
    """Returns a copy of a _go_module_info struct with the sum set"""
    return _go_module_info(
        importpath = info.importpath,
        repo_name = info.repo_name,
        version = info.version,
        pre_replace_version = info.pre_replace_version,
        sum = sum,
        replace_path = info.replace_path,
        local_path = info.local_path,
        go_mod_label = info.go_mod_label,
        need_go_mod = info.need_go_mod,
    )

def _go_version(module_ctx, go_tool, go_env):
    """
    Determines the version of the Go toolchain by running 'go version'

    Example outputs:

        go version go1.27rc3 darwin/arm64
        go version go1.28-devel_abc123 linux/amd64
        go version devel go1.24-abc123 Thu Jan 1 00:00:00 2024 +0000 linux/amd64

    The last form was printed by development builds before Go 1.25.

    Returns:
        a version string, or None after calling module_ctx.fail. The version
        string has no "go" prefix and can be used in a go directive, like
        "1.27rc3". For development versions
        like "1.28-devel_abc123", which are not valid in go directives, it
        is only the numeric part, like "1.28", which is what Go itself uses
        as the version of such a toolchain.
    """
    result = env_execute(module_ctx, [go_tool, "version"], go_env)
    if result.return_code != 0:
        module_ctx.fail("determining go version: {}".format(result.stderr))
        return None
    output = result.stdout
    words = output.split(" ")
    if len(words) > 3 and words[2] == "devel":
        toolchain = words[3]
    elif len(words) > 2:
        toolchain = words[2]
    else:
        toolchain = ""
    if not toolchain.startswith("go") or not _parse_go_version(toolchain):
        module_ctx.fail("could not parse output of 'go version': {}".format(output.strip()))
        return None
    version_str = toolchain[len("go"):]
    if "-" in version_str:
        version_str = ".".join([str(n) for n in _parse_go_version(version_str)])
    return version_str

def _parse_go_version(v):
    """
    Parses a go version like "go1.23" or "go1.27.8" or "go1.18beta2"

    Drops the "go" prefix if present and any suffix after the version numbers
    like "rc3", "beta2", or "-devel_abc123".

    Returns:
        an array of integers that can be compared to other versions, empty if
        the string does not start with a version number
    """
    if v.startswith("go"):
        v = v[2:]
    for i, c in enumerate(v.elems()):
        if c != "." and (c < "0" or "9" < c):
            v = v[:i]
            break
    return [int(part) for part in v.split(".") if part != ""]

def _bazel_dep_version_conflicts(bazel_dep_version, go_version, indirect):
    """
    Reports whether a Bazel module's version conflicts with a requested Go module version

    Bazel module versions may use relaxed semver with more than three release
    components (like "1.2.3.bcr.1" for a patched registry entry), which
    provides the same Go module as "v1.2.3". Modules with a non-registry
    override like local_path_override have an empty version, which can't be
    compared. A newer Bazel module satisfies an indirect requirement; only a
    direct requirement should match exactly, since the go.mod file is
    supposed to be tidy.

    Args:
        bazel_dep_version: the Bazel module's version, without a 'v' prefix.
        go_version: the requested Go module version, with or without a 'v'
            prefix.
        indirect: whether the requirement is indirect.

    Returns:
        True if a conflict should be reported.
    """
    if not bazel_dep_version:
        return False
    bazel_version = semver.make_strict(semver.to_comparable(bazel_dep_version, relaxed = True))
    requested_version = semver.to_comparable(go_version)
    if bazel_version == requested_version:
        return False
    return bazel_version < requested_version or not indirect

def _bazel_dep_go_version(bazel_dep_version):
    """Returns the Go module version corresponding to a Bazel module version, like "v1.2.3" for "1.2.3.bcr.1"."""
    release, _, _ = bazel_dep_version.partition("+")
    release, dash, prerelease = release.partition("-")
    return "v" + ".".join(release.split(".")[:3]) + dash + prerelease

def _normalize_version(version):
    """Strips a leading 'v' from a Go module version for comparison."""
    if version.startswith("v"):
        return version[1:]
    return version

def _canonical_module_version(version):
    """Adds the leading 'v' that Go requires in module versions if it is missing.

    go_deps.module tags may omit it. This is accepted for compatibility with
    earlier versions of go_deps, but intentionally not documented.
    """
    if version.startswith("v"):
        return version
    return "v" + version

def _collect_reserved_repo_names(module_ctx, bazel_go_modules):
    """Returns repo names already taken by Bazel modules before declaring go_repository rules.

    Maps repo name to a struct describing what owns the name. Used to detect
    collisions between go_repository rules, Bazel module names, and Go modules
    provided via go_deps.from_file.
    """
    reserved = {}
    for module in module_ctx.modules:
        reserved[module.name] = struct(
            kind = "bazel_module",
            bazel_module_name = module.name,
        )
    for info in bazel_go_modules.values():
        if info.repo_name in reserved:
            continue
        reserved[info.repo_name] = struct(
            kind = "bazel_go_module",
            importpath = info.importpath,
            bazel_module_name = info.bazel_dep_name,
        )
    return reserved

def _check_for_version_conflict(
        module_ctx,
        go_modules,
        bazel_go_modules,
        root_module_tags,
        root_required_mods,
        replacements,
        archive_overrides,
        report_error,
        reserved_repo_names):
    """
    Reports problems with module selections and repository names.

    Bazel's module system selects Bazel module versions before go_deps runs,
    and there's no way to override it. We report errors when the user attempts
    to select a different version through Go.

    Args:
        module_ctx: the module context, used for hard failures.
        go_modules: a dict mapping Go module path to
            _go_module_info structs.
        bazel_go_modules: a dict mapping Go module path to _bazel_go_mod_info
            structs.
        root_module_tags: a list of go_deps.module tags from the root Bazel
            mdoule. We don't report problems with other tags because the user
            can't do anything about them.
        root_required_mods: a dict mapping Go module paths to _go_require_info
            structs for modules required from the root Bazel module.
        replacements: a dict mapping (importpath, version) pairs to either
            (importpath, version) or (directory, None) Go module replacements.
        archive_overrides: a dict mapping Go module paths to archive_override
            tags. These modules don't need a go.sum entry.
        report_error: module_ctx.print, module_ctx.fail, or a no-op function,
            depending on go_deps.config(checks).
        reserved_repo_names: mutable dict of repo names already in use, updated
            with each go_repository that will be declared. Used to detect name
            collisions and decide whether to declare the rules_proto shim.
    """
    root_replaced_paths = {path: None for path, _ in replacements}
    for path in root_replaced_paths:
        bazel_dep = bazel_go_modules.get(path)
        if bazel_dep and not bazel_dep.is_root:
            report_error("""\
Go module {importpath} is provided by Bazel module "{bazel_dep_name}", but the root module replaces it in go.mod or go.work.
Bazel builds the Bazel module's sources; the replace directive only affects version selection.
To use different sources for the module, override the Bazel module in MODULE.bazel instead,
for example with local_path_override.
""".format(
                importpath = path,
                bazel_dep_name = bazel_dep.bazel_dep_name,
            ))

    for path, require in root_required_mods.items():
        bazel_dep = bazel_go_modules.get(path)
        if (not bazel_dep or
            bazel_dep.go_mod_label.package != "" or
            bazel_dep.from_go_work):
            # Skip check if the module is not in the root directory, for example,
            # Gazelle's v2/go.mod, or if the Bazel module exposes multiple Go
            # modules through go.work. In those cases, there's not a good
            # correspondence between Bazel module version and Go module version.
            continue
        if (not bazel_dep.is_root and
            _bazel_dep_version_conflicts(bazel_dep.bazel_dep_version, require.version, require.indirect)):
            report_error("""\
Version conflict found for Go module {importpath}:
    provided by Bazel module:       {bazel_dep_version}
    requested by go_deps.from_file: {require_version}
To correct this:
    1. Update the bazel_dep for {bazel_dep_name} in MODULE.bazel.
    2. Or update go.mod with 'go get {importpath}@{bazel_dep_go_version}'.
""".format(
                importpath = path,
                bazel_dep_name = bazel_dep.bazel_dep_name,
                bazel_dep_version = bazel_dep.bazel_dep_version,
                bazel_dep_go_version = _bazel_dep_go_version(bazel_dep.bazel_dep_version),
                require_version = _normalize_version(require.version),
            ))

    for tag in root_module_tags:
        if tag.path in bazel_go_modules:
            if tag.local_path != "":
                report_error("""\
Version conflict found for Go module {importpath}:
    provided by Bazel module:    {bazel_dep_version}
    requested by go_deps.module: local_path {local_path}
To replace the content of a Bazel module, use local_path_override.
""".format(
                    importpath = tag.path,
                    bazel_dep_version = bazel_go_modules[tag.path].bazel_dep_version,
                    local_path = tag.local_path,
                ))
                continue
            if _bazel_dep_version_conflicts(bazel_go_modules[tag.path].bazel_dep_version, tag.version, tag.indirect):
                report_error("""\
Version conflict found for Go module {importpath}:
    provided by Bazel module:    {bazel_dep_version}
    requested by go_deps.module: {tag_version}
To correct this:
    1. Drop the go_deps.module tag for {importpath} in MODULE.bazel.
    2. Or drop the bazel_dep for {bazel_dep_name} in MODULE.bazel.
""".format(
                    importpath = tag.path,
                    bazel_dep_name = bazel_go_modules[tag.path].bazel_dep_name,
                    bazel_dep_version = bazel_go_modules[tag.path].bazel_dep_version,
                    tag_version = tag.version,
                ))
                continue
            continue

        # Compare with the version selected before replacement: a replace
        # directive changes the content, not the requested version.
        go_module = go_modules[tag.path]
        tag_version = _canonical_module_version(tag.version)
        if go_module.pre_replace_version != None and tag_version != go_module.pre_replace_version:
            report_error("""\
Version conflict found for Go module {importpath}:
    requested with go_deps.module: {tag_version}
    selected by Go:                {go_version}
To correct this:
    1. Set the go_deps.module version to {go_version}.
    2. Ensure that no higher version is requested in any MODULE.bazel, go.mod,
       or go.work file. When using go_deps.from_file, you can use 'go get'
       to downgrade indirect dependencies if needed.
""".format(
                importpath = go_module.importpath,
                tag_version = tag_version,
                go_version = go_module.pre_replace_version,
            ))

    root_module_tag_paths = {tag.path: True for tag in root_module_tags}
    for path, require in root_required_mods.items():
        if (require.indirect or
            path in bazel_go_modules or
            path in root_module_tag_paths):
            continue
        go_module = go_modules[path]
        if go_module.pre_replace_version != None and require.version != go_module.pre_replace_version:
            report_error("""\
Version conflict found for Go module {importpath}:
    requested in root module: {require_version}
    selected by Go:           {go_version}
To correct this:
    1. Set the requested version to {go_version}.
    2. Ensure that no higher version is requested in any MODULE.bazel, go.mod,
       or go.work file. When using go_deps.from_file, you can use 'go get'
       to downgrade indirect dependencies if needed.
""".format(
                importpath = path,
                require_version = require.version,
                go_version = go_module.pre_replace_version,
            ))

    for path, go_module in go_modules.items():
        if path not in root_required_mods or go_module.version == None or path in archive_overrides:
            continue
        if (go_module.go_mod_label == None and
            go_module.sum == None and
            go_module.local_path == None):
            if go_module.replace_path != None:
                # 'go get' would change the require directive, not the replace.
                fix = "Run 'go mod download {importpath}' to update go.sum.".format(importpath = path)
            else:
                fix = "Run 'go get {importpath}@{go_version}' to update go.mod and go.sum.".format(
                    importpath = path,
                    go_version = go_module.version,
                )
            report_error("""\
Missing go.sum entry for Go module {importpath}:
    selected by Go: {go_version}
To correct this:
    {fix}
""".format(
                importpath = path,
                go_version = go_module.version,
                fix = fix,
            ))

    for go_module in go_modules.values():
        if not _should_declare_go_repository(module_ctx, go_module):
            continue
        existing = reserved_repo_names.get(go_module.repo_name)
        if existing:
            if existing.kind == "go_repository":
                module_ctx.fail("Go module {prev_path} and {path} will resolve to the same Bazel repo name: {name}. While Go allows modules to only differ in case, this isn't supported in Gazelle. Please ensure you only use one of these modules in your go.mod(s), or assign a distinct repo name to one of them via the \"repo_name\" attribute of a \"module_override\" tag.".format(
                    prev_path = existing.importpath,
                    path = go_module.importpath,
                    name = go_module.repo_name,
                ))
            elif existing.kind == "bazel_module":
                module_ctx.fail("Go module {path} will resolve to Bazel repo name \"{name}\", which is already used by Bazel module \"{bazel_module_name}\".".format(
                    path = go_module.importpath,
                    name = go_module.repo_name,
                    bazel_module_name = existing.bazel_module_name,
                ))
            else:
                module_ctx.fail("Go module {path} will resolve to Bazel repo name \"{name}\", which is already used by Go module \"{importpath}\" from Bazel module \"{bazel_module_name}\".".format(
                    path = go_module.importpath,
                    name = go_module.repo_name,
                    importpath = existing.importpath,
                    bazel_module_name = existing.bazel_module_name,
                ))
            return
        reserved_repo_names[go_module.repo_name] = struct(
            kind = "go_repository",
            importpath = go_module.importpath,
        )

def _decode_json_stream(s):
    """
    Decodes a sequence of JSON objects printed by 'go list -m -json' or 'go mod download -json'

    json.decode parses a single JSON value, but the go command prints one JSON
    object per module, separated by newlines. Split on the boundary between
    objects before decoding each value.
    """
    sep = "\n}\n"
    return [
        json.decode(part.strip() + sep)
        for part in s.split(sep)
        if part.strip() != ""
    ]

_GAZELLE_DEFAULT_ATTRIBUTES = struct(
    build_file_generation = "on",
    build_extra_args = [],
    directives = [],
)

_GAZELLE_ATTRS = {
    "build_file_generation": attr.string(
        default = _GAZELLE_DEFAULT_ATTRIBUTES.build_file_generation,
        doc = """One of `"auto"`, `"on"` (default), `"off"`, `"clean"`.

        Whether Gazelle should generate build files for the Go module.

        Although "auto" is the default globally for build_file_generation,
        if a `"gazelle_override"` or `"gazelle_default_attributes"` tag is present
        for a Go module, the `"build_file_generation"` attribute will default to "on"
        since these tags indicate the presence of `"directives"` or `"build_extra_args"`.

        In `"auto"` mode, Gazelle will run if there is no build file in the Go
        module's root directory.

        In `"clean"` mode, Gazelle will first remove any existing build files.

        """,
        values = [
            "auto",
            "off",
            "on",
            "clean",
        ],
    ),
    "build_extra_args": attr.string_list(
        default = _GAZELLE_DEFAULT_ATTRIBUTES.build_extra_args,
        doc = """
        A list of additional command line arguments to pass to Gazelle when generating build files.
        """,
    ),
    "directives": attr.string_list(
        default = _GAZELLE_DEFAULT_ATTRIBUTES.directives,
        doc = """Gazelle configuration directives to use for this Go module's external repository.

        Each directive uses the same format as those that Gazelle
        accepts as comments in Bazel source files, with the
        directive name followed by optional arguments separated by
        whitespace.""",
    ),
}

def _wrap_module_ctx_for_testability(module_ctx):
    """Wraps a real module_ctx for use in functions that can be unit tested.

    Unit tests can mock module_ctx to simulate reading files, executing commands,
    and so on. Unfortunately, they cannot mock repository rule registration,
    which is the main thing tests need to verify. So we add a "declare_repo"
    method to be used instead of calling a repo rule directly. In tests, the mock
    module_ctx has this already.
    """
    if hasattr(module_ctx, "declare_repo"):
        return module_ctx
    return struct(
        declare_repo = lambda rule, **kwargs: rule(**kwargs),
        print = print,
        fail = fail,
        failed = lambda: False,
        **{k: getattr(module_ctx, k) for k in dir(module_ctx)}
    )

SLOW_CORRECT_MODE = "slow_correct"
FAST_IMPRECISE_MODE = "fast_imprecise"

_config_tag = tag_class(
    doc = "Configures the general behavior of the go_deps extension.",
    attrs = {
        "checks": attr.string(
            doc = """\
            How to handle problems with inconsistent versions, like a Go module being
            requested at different versions with go_deps.module and go.mod.
            "error" fails the build when an inconsistency is detected.
            "warning" prints a message. "off" suppresses these messages.
            """,
            values = ["off", "warning", "error"],
            default = "warning",
        ),
        "check_direct_dependencies": attr.string(
            doc = "DEPRECATED: Use `checks` instead. If set, it takes the place of `checks`.",
            values = ["", "off", "warning", "error"],
            default = "",
        ),
        "go_env": attr.string_dict(
            doc = "The environment variables to use when fetching Go dependencies or running the `@rules_go//go` tool.",
        ),
        "go_env_inherit": attr.string_list(
            doc = """\
            Host environment variable names to inherit when fetching Go dependencies or running the `@rules_go//go` tool.
            Proxy, sum database, authentication, and TLS settings such as `GOPROXY`, `GOSUMDB`, `GOAUTH`, `HTTPS_PROXY`,
            and `SSL_CERT_FILE` are always taken from the host, from `go env` where Go manages them.
            """,
        ),
        "generate_mod_tidy_config": attr.bool(doc = "Expose patched module source directories for Go module tooling."),
        "debug_mode": attr.bool(doc = "Whether or not to print stdout and stderr messages from gazelle", default = False),
        "version_selection": attr.string(
            doc = """\
            How go_deps selects Go module versions. "slow_correct" uses 'go list -m'
            in a synthetic go.work workspace, which fetches go.mod files for all direct
            requirements and possibly more (see https://go.dev/ref/mod#graph-pruning).
            "fast_imprecise" only considers direct requirements from 'module' tags
            and go.mod files referenced by 'from_file' directives. "fast_imprecise"
            may select lower versions of modules than Go does, but it does not need
            a Go toolchain. If unset, "slow_correct" is used if the root module has
            'module' or 'from_file' tags, and "fast_imprecise" is used otherwise.
            """,
            values = ["", SLOW_CORRECT_MODE, FAST_IMPRECISE_MODE],
            default = "",
        ),
    },
)

_from_file_tag = tag_class(
    doc = """
    Imports Go module dependencies from either a go.mod file or a go.work file.

    All direct and indirect dependencies of the specified module will be imported, but only direct dependencies should
    be imported into the scope of the using module via `use_repo` calls. Use `bazel mod tidy` to update these calls
    automatically.
    """,
    attrs = {
        "go_mod": attr.label(mandatory = False),
        "go_work": attr.label(mandatory = False),
        "fail_on_version_conflict": attr.bool(
            default = False,
            doc = 'DEPRECATED: Use `go_deps.config(checks = "error")` instead.',
        ),
    },
)

_module_tag = tag_class(
    doc = """Declare a single Go module dependency. Prefer using `from_file` instead.""",
    attrs = {
        "path": attr.string(
            doc = """The module path.""",
            mandatory = True,
        ),
        "version": attr.string(
            doc = """The module version, like "v1.2.3". """,
            mandatory = True,
        ),
        "sum": attr.string(
            doc = """\
            The go.sum checksum of the module's zip file ("h1:..."). Required unless `local_path` is
            set or a `go_deps.archive_override` applies to the module.
            """,
        ),
        "indirect": attr.bool(
            doc = """Whether this Go module is an indirect dependency.""",
            default = False,
        ),
        "local_path": attr.string(
            doc = """\
            Path to a directory containing the Go module's source code, used instead of downloading
            the module, like a directory replacement in a go.mod file. Relative paths are resolved
            relative to the workspace. Only allowed in the root Bazel module.
            """,
            mandatory = False,
        ),
    },
)

_archive_override_tag = tag_class(
    attrs = {
        "path": attr.string(
            doc = """The Go module path for the repository to be overridden.

            This module path must be defined by other tags in this
            extension within this Bazel module.""",
            mandatory = True,
        ),
        "urls": attr.string_list(
            doc = """A list of HTTP(S) URLs where an archive containing the project can be
            downloaded. Bazel will attempt to download from the first URL; the others
            are mirrors.""",
        ),
        "strip_prefix": attr.string(
            doc = """If the repository is downloaded via HTTP (`urls` is set), this is a
            directory prefix to strip. See [`http_archive.strip_prefix`].""",
        ),
        "sha256": attr.string(
            doc = """If the repository is downloaded via HTTP (`urls` is set), this is the
            SHA-256 sum of the downloaded archive. When set, Bazel will verify the archive
            against this sum before extracting it.""",
        ),
        "patches": attr.label_list(
            doc = "A list of patches to apply to the repository *after* gazelle runs.",
        ),
        "patch_strip": attr.int(
            default = 0,
            doc = "The number of leading path segments to be stripped from the file name in the patches.",
        ),
        "patch_cmds": attr.string_list(
            doc = "Commands to run in the repository after patches are applied.",
        ),
    },
    doc = "Override the default source location on a given Go module in this extension.",
)

_gazelle_override_tag = tag_class(
    attrs = {
        "path": attr.string(
            doc = """The Go module path for the repository to be overridden.

            This module path must be defined by other tags in this
            extension within this Bazel module.""",
            mandatory = True,
        ),
    } | _GAZELLE_ATTRS,
    doc = "Override Gazelle's behavior on a given Go module defined by other tags in this extension.",
)

_gazelle_default_attributes_tag = tag_class(
    attrs = _GAZELLE_ATTRS,
    doc = "Override Gazelle's default attribute values for all modules in this extension.",
)

_module_override_tag = tag_class(
    attrs = {
        "path": attr.string(
            doc = """The Go module path for the repository to be overridden.

            This module path must be defined by other tags in this
            extension within this Bazel module.""",
            mandatory = True,
        ),
        "patches": attr.label_list(
            doc = "A list of patches to apply to the repository *after* gazelle runs.",
        ),
        "patch_strip": attr.int(
            default = 0,
            doc = "The number of leading path segments to be stripped from the file name in the patches.",
        ),
        "patch_cmds": attr.string_list(
            doc = "Commands to run in the repository after patches are applied.",
        ),
        "repo_name": attr.string(
            doc = """The Bazel repository name to use for this Go module.

            By default, Gazelle derives the repository name from the module's
            import path. Two distinct modules whose import paths differ only by
            "/" vs "_" (or only by case) derive the same default name, which
            Gazelle rejects with an error. When both are pulled in transitively,
            dropping one from the go.mod is not always possible. Setting this
            attribute lets the root module assign a distinct repository name to
            one of the colliding modules so they can coexist. The collision
            check still runs on the resulting names.""",
        ),
    },
    doc = "Override the definition of a Go module defined by other tags in this extension, e.g. to apply patches or change its Bazel repository name.",
)

# Older Gazelle versions generated BUILD files that load proto_library from
# @rules_proto//proto:defs.bzl.
_RULES_PROTO_COMPAT_DEFS_BZL = '''\
"""Forwards proto_library from its new home in Protobuf, as previously provided by @rules_proto//proto:defs.bzl.

This repository is generated by the go_deps module extension of Gazelle, which no longer depends
on rules_proto. It keeps the BUILD files of Go modules working that were generated by older
versions of Gazelle and thus still load proto_library from @rules_proto
(https://github.com/bazel-contrib/bazel-gazelle/issues/2358).

BUILD files that load other symbols from @rules_proto can be regenerated by adding a
go_deps.gazelle_override tag with build_file_generation = "clean" for the Go module to the
relevant MODULE.bazel file.
"""

load("@com_google_protobuf//bazel:proto_library.bzl", _proto_library = "proto_library")

proto_library = _proto_library
'''

def _rules_proto_compat_impl(ctx):
    ctx.file("WORKSPACE")
    ctx.file("proto/BUILD.bazel")
    ctx.file("proto/defs.bzl", _RULES_PROTO_COMPAT_DEFS_BZL)

_rules_proto_compat = repository_rule(
    implementation = _rules_proto_compat_impl,
    doc = """Compatibility shim for @rules_proto, which Gazelle no longer depends on, that keeps
    the BUILD files of Go modules working that still load proto rules from it.""",
)

go_deps = module_extension(
    implementation = go_deps_impl,
    tag_classes = {
        "archive_override": _archive_override_tag,
        "config": _config_tag,
        "from_file": _from_file_tag,
        "gazelle_override": _gazelle_override_tag,
        "gazelle_default_attributes": _gazelle_default_attributes_tag,
        "module": _module_tag,
        "module_override": _module_override_tag,
    },
    doc = """go_deps downloads Go modules at the same versions that Go uses,
automatically generating build files for non-Bazel modules with Gazelle.

In most cases, you can import your dependencies directly from `go.mod` or
`go.work` with the `from_file` tag:

    go_deps = use_extension("@gazelle//:extensions.bzl", "go_deps")

    go_deps.from_file(go_mod = "//:go.mod")

You can specify other tags to override specific downloads or change Gazelle
settings.

go_deps tries to match `go list -m` behavior as much as possible. If a Go
module is provided by Bazel though (with `bazel_dep`), that version is always
selected and cannot be overridden. `replace` directives, `config` tags,
and similar mechanisms are only effective in the root Bazel module; using
override tags in other Bazel modules is an error.
""",
)
