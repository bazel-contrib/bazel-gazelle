load("@bazel_gazelle_is_bazel_module//:defs.bzl", "GAZELLE_IS_BAZEL_MODULE")
load("@bazel_skylib//lib:unittest.bzl", "asserts", "unittest")
load("@rules_testing//lib:truth.bzl", "matching", "subjects", "truth")
load("//internal/bzlmod:go_deps.bzl", "go_deps_impl")
load("//tests/bzlmod:go_deps_test_case.bzl", "parse_go_deps_test_case")
load("//tests/bzlmod/go_deps:archive_override.bzl", ARCHIVE_OVERRIDE_TEST = "TEST")
load("//tests/bzlmod/go_deps:archive_override_unmatched.bzl", ARCHIVE_OVERRIDE_UNMATCHED_TEST = "TEST")
load("//tests/bzlmod/go_deps:bcr_go_mod.bzl", BCR_GO_MOD_TEST = "TEST")
load("//tests/bzlmod/go_deps:bcr_go_mod_fast_imprecise.bzl", BCR_GO_MOD_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:build_naming_conventions.bzl", BUILD_NAMING_CONVENTIONS_TEST = "TEST")
load("//tests/bzlmod/go_deps:check_direct_dependencies.bzl", CHECK_DIRECT_DEPENDENCIES_TEST = "TEST")
load("//tests/bzlmod/go_deps:config_go_env_fast_imprecise.bzl", CONFIG_GO_ENV_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:config_prefix_dirs.bzl", CONFIG_PREFIX_DIRS_TEST = "TEST")
load("//tests/bzlmod/go_deps:debug_mode.bzl", DEBUG_MODE_TEST = "TEST")
load("//tests/bzlmod/go_deps:default_gazelle_overrides.bzl", DEFAULT_GAZELLE_OVERRIDES_TEST = "TEST")
load("//tests/bzlmod/go_deps:dep_files.bzl", DEP_FILES_TEST = "TEST")
load("//tests/bzlmod/go_deps:duplicate_module_tag.bzl", DUPLICATE_MODULE_TAG_TEST = "TEST")
load("//tests/bzlmod/go_deps:empty.bzl", EMPTY_TEST = "TEST")
load("//tests/bzlmod/go_deps:facts_all.bzl", FACTS_ALL_TEST = "TEST")
load("//tests/bzlmod/go_deps:facts_gonoproxy.bzl", FACTS_GONOPROXY_TEST = "TEST")
load("//tests/bzlmod/go_deps:facts_goprivate.bzl", FACTS_GOPRIVATE_TEST = "TEST")
load("//tests/bzlmod/go_deps:facts_stale.bzl", FACTS_STALE_TEST = "TEST")
load("//tests/bzlmod/go_deps:from_file_dev_deps.bzl", FROM_FILE_DEV_DEPS_TEST = "TEST")
load("//tests/bzlmod/go_deps:from_file_dev_deps_fast_imprecise.bzl", FROM_FILE_DEV_DEPS_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:from_file_not_go_mod.bzl", FROM_FILE_NOT_GO_MOD_TEST = "TEST")
load("//tests/bzlmod/go_deps:gazelle_default_attributes.bzl", GAZELLE_DEFAULT_ATTRIBUTES_TEST = "TEST")
load("//tests/bzlmod/go_deps:gazelle_default_attributes_not_root.bzl", GAZELLE_DEFAULT_ATTRIBUTES_NOT_ROOT_TEST = "TEST")
load("//tests/bzlmod/go_deps:gazelle_override.bzl", GAZELLE_OVERRIDE_TEST = "TEST")
load("//tests/bzlmod/go_deps:gazelle_override_invalid_directive.bzl", GAZELLE_OVERRIDE_INVALID_DIRECTIVE_TEST = "TEST")
load("//tests/bzlmod/go_deps:go_mod_no_go_directive.bzl", GO_MOD_NO_GO_DIRECTIVE_TEST = "TEST")
load("//tests/bzlmod/go_deps:go_version_devel.bzl", GO_VERSION_DEVEL_TEST = "TEST")
load("//tests/bzlmod/go_deps:go_version_low.bzl", GO_VERSION_LOW_TEST = "TEST")
load("//tests/bzlmod/go_deps:go_work_version_skip.bzl", GO_WORK_VERSION_SKIP_TEST = "TEST")
load("//tests/bzlmod/go_deps:isolate.bzl", ISOLATE_TEST = "TEST")
load("//tests/bzlmod/go_deps:missing_sum.bzl", MISSING_SUM_TEST = "TEST")
load("//tests/bzlmod/go_deps:missing_sum_download.bzl", MISSING_SUM_DOWNLOAD_TEST = "TEST")
load("//tests/bzlmod/go_deps:missing_sum_facts.bzl", MISSING_SUM_FACTS_TEST = "TEST")
load("//tests/bzlmod/go_deps:module.bzl", MODULE_TEST = "TEST")
load("//tests/bzlmod/go_deps:module_dev_deps.bzl", MODULE_DEV_DEPS_TEST = "TEST")
load("//tests/bzlmod/go_deps:module_local_path.bzl", MODULE_LOCAL_PATH_TEST = "TEST")
load("//tests/bzlmod/go_deps:module_local_path_conflict.bzl", MODULE_LOCAL_PATH_CONFLICT_TEST = "TEST")
load("//tests/bzlmod/go_deps:module_local_path_fast_imprecise.bzl", MODULE_LOCAL_PATH_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:module_override.bzl", MODULE_OVERRIDE_TEST = "TEST")
load("//tests/bzlmod/go_deps:module_tag_version_normalize.bzl", MODULE_TAG_VERSION_NORMALIZE_TEST = "TEST")
load("//tests/bzlmod/go_deps:module_tag_version_normalize_fast_imprecise.bzl", MODULE_TAG_VERSION_NORMALIZE_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:mvs.bzl", MVS_TEST = "TEST")
load("//tests/bzlmod/go_deps:mvs_fast_imprecise.bzl", MVS_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:no_root_usage.bzl", NO_ROOT_USAGE_TEST = "TEST")
load("//tests/bzlmod/go_deps:override_bazel_module.bzl", OVERRIDE_BAZEL_MODULE_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_bazel_module.bzl", REPLACE_BAZEL_MODULE_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_dir_mod.bzl", REPLACE_DIR_MOD_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_dir_mod_fast_imprecise.bzl", REPLACE_DIR_MOD_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_dir_work.bzl", REPLACE_DIR_WORK_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_dir_work_fast_imprecise.bzl", REPLACE_DIR_WORK_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_ignore_not_root.bzl", REPLACE_IGNORE_NOT_ROOT_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_version_mod.bzl", REPLACE_VERSION_MOD_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_version_work.bzl", REPLACE_VERSION_WORK_TEST = "TEST")
load("//tests/bzlmod/go_deps:replace_version_work_fast_imprecise.bzl", REPLACE_VERSION_WORK_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:repo_name_collision.bzl", REPO_NAME_COLLISION_TEST = "TEST")
load("//tests/bzlmod/go_deps:rules_proto_compat.bzl", RULES_PROTO_COMPAT_TEST = "TEST")
load("//tests/bzlmod/go_deps:sum_conflict.bzl", SUM_CONFLICT_TEST = "TEST")
load("//tests/bzlmod/go_deps:tool.bzl", TOOL_TEST = "TEST")
load("//tests/bzlmod/go_deps:version_conflict_checks.bzl", VERSION_CONFLICT_CHECKS_TEST = "TEST")
load("//tests/bzlmod/go_deps:work_mixed_direct.bzl", WORK_MIXED_DIRECT_TEST = "TEST")
load("//tests/bzlmod/go_deps:work_mixed_direct_fast_imprecise.bzl", WORK_MIXED_DIRECT_FAST_IMPRECISE_TEST = "TEST")
load("//tests/bzlmod/go_deps:work_no_use.bzl", WORK_NO_USE_TEST = "TEST")
load("//tests/bzlmod/go_deps:work_use_absolute.bzl", WORK_USE_ABSOLUTE_TEST = "TEST")
load("//tests/bzlmod/go_deps:work_use_escape.bzl", WORK_USE_ESCAPE_TEST = "TEST")
load("//tests/bzlmod/go_deps:work_use_relative.bzl", WORK_USE_RELATIVE_TEST = "TEST")
load("//tests/bzlmod/go_deps:workspace_mvs_pruning.bzl", WORKSPACE_MVS_PRUNING_TEST = "TEST")
load("//tests/bzlmod/go_deps:workspace_mvs_pruning_fast_imprecise.bzl", WORKSPACE_MVS_PRUNING_FAST_IMPRECISE_TEST = "TEST")

# Keep sorted
_GO_DEPS_TEST_CASES = [
    ARCHIVE_OVERRIDE_TEST,
    ARCHIVE_OVERRIDE_UNMATCHED_TEST,
    BUILD_NAMING_CONVENTIONS_TEST,
    BCR_GO_MOD_FAST_IMPRECISE_TEST,
    BCR_GO_MOD_TEST,
    CHECK_DIRECT_DEPENDENCIES_TEST,
    CONFIG_GO_ENV_FAST_IMPRECISE_TEST,
    CONFIG_PREFIX_DIRS_TEST,
    DEBUG_MODE_TEST,
    DEFAULT_GAZELLE_OVERRIDES_TEST,
    DEP_FILES_TEST,
    DUPLICATE_MODULE_TAG_TEST,
    EMPTY_TEST,
    FACTS_ALL_TEST,
    FACTS_GONOPROXY_TEST,
    FACTS_GOPRIVATE_TEST,
    FACTS_STALE_TEST,
    FROM_FILE_DEV_DEPS_FAST_IMPRECISE_TEST,
    FROM_FILE_DEV_DEPS_TEST,
    FROM_FILE_NOT_GO_MOD_TEST,
    GAZELLE_DEFAULT_ATTRIBUTES_TEST,
    GAZELLE_DEFAULT_ATTRIBUTES_NOT_ROOT_TEST,
    GAZELLE_OVERRIDE_TEST,
    GAZELLE_OVERRIDE_INVALID_DIRECTIVE_TEST,
    GO_MOD_NO_GO_DIRECTIVE_TEST,
    GO_VERSION_DEVEL_TEST,
    GO_VERSION_LOW_TEST,
    GO_WORK_VERSION_SKIP_TEST,
    ISOLATE_TEST,
    MODULE_DEV_DEPS_TEST,
    MODULE_LOCAL_PATH_FAST_IMPRECISE_TEST,
    MODULE_LOCAL_PATH_TEST,
    MODULE_LOCAL_PATH_CONFLICT_TEST,
    MODULE_OVERRIDE_TEST,
    MODULE_TAG_VERSION_NORMALIZE_FAST_IMPRECISE_TEST,
    MODULE_TAG_VERSION_NORMALIZE_TEST,
    MODULE_TEST,
    MISSING_SUM_TEST,
    MISSING_SUM_DOWNLOAD_TEST,
    MISSING_SUM_FACTS_TEST,
    MVS_FAST_IMPRECISE_TEST,
    MVS_TEST,
    NO_ROOT_USAGE_TEST,
    OVERRIDE_BAZEL_MODULE_TEST,
    REPLACE_BAZEL_MODULE_TEST,
    REPLACE_DIR_MOD_FAST_IMPRECISE_TEST,
    REPLACE_DIR_MOD_TEST,
    REPLACE_DIR_WORK_FAST_IMPRECISE_TEST,
    REPLACE_DIR_WORK_TEST,
    REPLACE_IGNORE_NOT_ROOT_TEST,
    REPLACE_VERSION_MOD_TEST,
    REPLACE_VERSION_WORK_FAST_IMPRECISE_TEST,
    REPLACE_VERSION_WORK_TEST,
    REPO_NAME_COLLISION_TEST,
    RULES_PROTO_COMPAT_TEST,
    SUM_CONFLICT_TEST,
    TOOL_TEST,
    VERSION_CONFLICT_CHECKS_TEST,
    WORK_MIXED_DIRECT_FAST_IMPRECISE_TEST,
    WORK_MIXED_DIRECT_TEST,
    WORK_NO_USE_TEST,
    WORK_USE_ABSOLUTE_TEST,
    WORK_USE_ESCAPE_TEST,
    WORK_USE_RELATIVE_TEST,
    WORKSPACE_MVS_PRUNING_FAST_IMPRECISE_TEST,
    WORKSPACE_MVS_PRUNING_TEST,
]

def _go_deps_test_impl(ctx):
    env = unittest.begin(ctx)
    expect = truth.expect(env)

    for case_json in _GO_DEPS_TEST_CASES:
        case = parse_go_deps_test_case(case_json)
        _run_go_deps_instance(env, expect, case, "main", False)
        for module in case.modules:
            if _tags_empty(module.tags_isolate):
                continue
            instance_name = module.name + "_isolate"
            _run_go_deps_instance(env, expect, case, instance_name, True, module)

    return unittest.end(env)

def _run_go_deps_instance(env, expect, case, instance_name, isolated, isolate_module = None):
    if instance_name not in case.want:
        if isolated:
            fail("test case {}: missing want for isolated instance {}".format(case.name, instance_name))

    want = case.want[instance_name]
    executions = case.executions.get(instance_name, {})
    module_ctx = _mock_module_ctx(case, executions, isolated, isolate_module)
    metadata = go_deps_impl(module_ctx)
    case_expect = expect.where(test_case = case.name, instance = instance_name)

    if want.fail:
        asserts.equals(env, None, metadata)
        _assert_messages_contain_substrings(
            case_expect,
            module_ctx._state.failed_messages,
            want.fail,
            "failed_messages",
        )
    else:
        if module_ctx._state.failed_messages:
            fail("test case {} ({}): unexpected fail messages: {}".format(
                case.name,
                instance_name,
                module_ctx._state.failed_messages,
            ))
        if metadata == None:
            fail("test case {} ({}): go_deps_impl did not return extension metadata".format(case.name, instance_name))

    # Every printed message must be expected by the test case so that
    # spurious warnings don't go unnoticed.
    _assert_messages_contain_substrings(
        case_expect,
        module_ctx._state.printed_messages,
        want.print,
        "printed_messages",
    )

    if metadata == None:
        return

    case_expect.that_value(
        metadata.reproducible,
        factory = subjects.bool,
        expr = "reproducible",
    ).equals(True)
    case_expect.that_collection(
        metadata.root_module_direct_deps,
        expr = "root_module_direct_deps",
    ).contains_exactly(want.root_module_direct_deps)
    case_expect.that_collection(
        metadata.root_module_direct_dev_deps,
        expr = "root_module_direct_dev_deps",
    ).contains_exactly(want.root_module_direct_dev_deps)
    case_expect.that_collection(
        module_ctx._state.repos.keys(),
        expr = "declared repos",
    ).contains_at_least([repo.name for repo in want.repos])

    if want.facts != None:
        case_expect.that_value(
            metadata.facts,
            factory = subjects.dict,
            expr = "facts",
        ).contains_exactly(want.facts)

    for want_repo in want.repos:
        if want_repo.name not in module_ctx._state.repos:
            continue
        case_expect.that_value(
            _struct_to_dict(module_ctx._state.repos[want_repo.name]),
            factory = subjects.dict,
            expr = "repo({})".format(want_repo.name),
        ).contains_at_least(_struct_to_dict(want_repo))

go_deps_test = unittest.make(_go_deps_test_impl)

def _patched_module_manifest_test_impl(ctx):  # type: (ctx) -> list
    env = unittest.begin(ctx)
    for enabled, dev in [(False, False), (True, False), (True, True)]:
        spec = json.decode(MODULE_OVERRIDE_TEST)
        tags = spec["modules"][0].setdefault("tags_dev" if dev else "tags", {})
        tags["config"] = [{"generate_mod_tidy_config": enabled}]
        case = parse_go_deps_test_case(json.encode(spec))
        module_ctx = _mock_module_ctx(case, case.executions.get("main", {}), False)
        metadata = go_deps_impl(module_ctx)
        name = "bazel_gazelle_go_mod_tidy_config"
        asserts.equals(env, enabled, name in module_ctx._state.repos)
        asserts.equals(env, enabled and not dev, name in metadata.root_module_direct_deps)
        asserts.equals(env, enabled and dev, name in metadata.root_module_direct_dev_deps)
        patched = module_ctx._state.repos["ex_mod"]
        asserts.equals(env, enabled, getattr(patched, "internal_only_do_not_use_generate_mod_tidy_config", False))
        if enabled:
            entries = module_ctx._state.repos[name].modules
            asserts.equals(env, 1, len(entries))
            entry = json.decode(entries["@ex_mod//_bazel_go_mod_tidy:ROOT"])
            asserts.equals(env, "golang.org/x/mod", entry["path"])
            asserts.equals(env, "v0.40.0", entry["version"])
    for source in [REPLACE_DIR_MOD_TEST, REPLACE_DIR_MOD_FAST_IMPRECISE_TEST]:
        for version, replacement in [("v0.40.0", "mod_replaced"), ("v0.41.0", "other_fork")]:
            spec = json.decode(source.replace("v0.40.0", version).replace("mod_replaced", replacement))
            tags = spec["modules"][0]["tags"]
            tags.setdefault("config", [{}])[0]["generate_mod_tidy_config"] = True
            tags["module_override"] = [{"path": "golang.org/x/mod", "patch_cmds": ["touch patched"]}]
            case = parse_go_deps_test_case(json.encode(spec))
            module_ctx = _mock_module_ctx(case, case.executions.get("main", {}), False)
            go_deps_impl(module_ctx)
            entries = module_ctx._state.repos["bazel_gazelle_go_mod_tidy_config"].modules
            entry = json.decode(entries["@org_golang_x_mod//_bazel_go_mod_tidy:ROOT"])
            asserts.equals(env, version, entry["version"])
            prefix = "/test/" if source == REPLACE_DIR_MOD_TEST else ""
            asserts.equals(env, prefix + "replace_dir_mod/" + replacement, entry["replace"])
            asserts.equals(env, None, entry["replace_version"])
    spec = json.decode(REPLACE_VERSION_WORK_TEST)
    tags = spec["modules"][0]["tags"]
    tags["config"] = [{"generate_mod_tidy_config": True}]
    tags["module_override"] = [{"path": "golang.org/x/mod", "patch_cmds": ["touch patched"]}]
    case = parse_go_deps_test_case(json.encode(spec))
    module_ctx = _mock_module_ctx(case, case.executions.get("main", {}), False)
    go_deps_impl(module_ctx)
    entries = module_ctx._state.repos["bazel_gazelle_go_mod_tidy_config"].modules
    entry = json.decode(entries["@org_golang_x_mod//_bazel_go_mod_tidy:ROOT"])
    asserts.equals(env, "v0.40.0", entry["version"])
    asserts.equals(env, "golang.org/x/mod", entry["replace"])
    asserts.equals(env, "v0.39.0", entry["replace_version"])
    return unittest.end(env)

patched_module_manifest_test = unittest.make(_patched_module_manifest_test_impl)

def _go_deps_host_vcs_env_test_impl(ctx):
    env = unittest.begin(ctx)
    expect = truth.expect(env)

    host_vcs = {
        "GIT_SSH_COMMAND": "ssh -o BatchMode=yes",
        "HOME": "/home/user",
        "PATH": "/usr/bin:/bin",
    }
    cache_go_env = {"GIT_SSH_COMMAND": "ssh -F /cache/ssh_config"}
    inherited = host_vcs | cache_go_env  # cache go.env wins
    overrides = {"GOENV": "/custom/go/env", "PATH": "/custom/bin"}
    download_cmd = "go mod download -json -- golang.org/x/exp/typeparams@v0.0.0-20231219180239-dc181d75b848"

    # (go_deps.config go_env, expected subset of each go command's env)
    for go_env, want in [
        ({}, inherited | {"GOENV": "off"}),
        (overrides, inherited | overrides),
        ({"GOENV": ""}, inherited | {"GOENV": "off"}),
    ]:
        spec = json.decode(MISSING_SUM_DOWNLOAD_TEST)
        if go_env:
            spec["modules"][0]["tags"]["config"] = [{"go_env": go_env}]
        case = parse_go_deps_test_case(json.encode(spec))
        module_ctx = _mock_module_ctx(
            case,
            case.executions["main"],
            False,
            environ = host_vcs | {"GOENV": "/host/go/env"},
            cache_go_env = cache_go_env,
        )
        asserts.true(env, go_deps_impl(module_ctx) != None)
        asserts.equals(env, [], module_ctx._state.failed_messages)

        recorded = {e.cmd: e.env for e in module_ctx._state.recorded_executions}
        for cmd in ("go version", "go list -m -json all", download_cmd):
            asserts.true(env, cmd in recorded, "expected command '{}' to run".format(cmd))
            got = recorded.get(cmd, {})
            expr = "env for '{}' with go_env {}".format(cmd, go_env)
            expect.that_value(got, factory = subjects.dict, expr = expr).contains_at_least(want)

        # Neither host settings nor the GOENV default reach go_repository's go.env.
        asserts.equals(
            env,
            go_env,
            module_ctx._state.repos["bazel_gazelle_go_repository_config"].go_env_overrides,
        )

    return unittest.end(env)

go_deps_host_vcs_env_test = unittest.make(_go_deps_host_vcs_env_test_impl)

def go_deps_test_suite(name):  # type: (str) -> None
    """Defines the go_deps tests and a test_suite that runs them.

    Args:
        name: name of the test_suite.
    """

    # go_deps is a module extension, so its tests only run with Bzlmod. Labels
    # in test cases and messages use Bzlmod's canonical form.
    tags = [] if GAZELLE_IS_BAZEL_MODULE else ["manual"]
    test_name = name + "_test_0"
    go_deps_test(
        name = test_name,
        tags = tags,
    )
    vcs_env_test_name = name + "_host_vcs_env_test"
    go_deps_host_vcs_env_test(
        name = vcs_env_test_name,
        tags = tags,
    )
    manifest_test_name = name + "_patched_module_manifest_test"
    patched_module_manifest_test(name = manifest_test_name, tags = tags)
    native.test_suite(
        name = name,
        tags = tags,
        tests = [":" + test_name, ":" + vcs_env_test_name, ":" + manifest_test_name],
    )

def _mock_module_ctx(case, executions, isolated, isolate_module = None, environ = {}, cache_go_env = {}):
    state = struct(
        case = case,
        repos = {},
        environ = environ,
        cache_go_env = cache_go_env,
        files = {},
        executions = executions,
        recorded_executions = [],
        printed_messages = [],
        failed_messages = [],
    )
    if isolated:
        modules = [_mock_isolated_module(isolate_module)]
    else:
        # Like Bazel, only pass modules that use the extension.
        modules = [_mock_module(m) for m in case.modules if not m.no_go_deps_usage]
    return struct(
        modules = modules,
        is_isolated = isolated,
        os = struct(
            arch = "arm64",
            environ = environ,
            name = "linux",
        ),
        execute = lambda arguments, environment = {}, working_directory = "": _mock_module_ctx_execute(state, arguments, environment),
        declare_repo = lambda rule, *, name, **kwargs: _mock_module_ctx_declare_repo(state, rule, name = name, **kwargs),
        download = lambda url, output, sha256 = "", allow_fail = False, block = True: _mock_module_ctx_download(state, url, output, sha256, block, allow_fail),
        facts = struct(get = lambda key, default = None: case.facts.get(key, default)),
        file = lambda path, content = "", executable = True: _mock_module_ctx_file(state, path, content),
        extension_metadata = lambda **kwargs: _mock_module_ctx_extension_metadata(**kwargs),
        getenv = state.environ.get,
        is_dev_dependency = lambda tag: getattr(tag, "_is_dev_dependency", False),
        path = lambda v: _mock_module_ctx_path(case, v),
        print = lambda msg, *args: _mock_module_ctx_print(state, msg),
        fail = lambda msg, *args: _mock_module_ctx_fail(state, msg),
        failed = lambda: len(state.failed_messages) > 0,
        read = lambda filename: _mock_module_ctx_read(state, filename),
        report_progress = lambda status: None,
        _state = state,
    )

def _mock_module_ctx_print(state, msg):
    state.printed_messages.append(msg)

def _mock_module_ctx_fail(state, msg):
    state.failed_messages.append(msg)

def _mock_isolated_module(module):
    return struct(
        name = module.name,
        is_root = False,
        version = module.version,
        tags = module.tags_isolate,
    )

def _mock_module(m):
    return struct(
        name = m.name,
        is_root = m.is_root,
        version = m.version,
        tags = _combine_tags(m.tags, m.tags_dev),
    )

def _combine_tags(tags, tags_dev):
    return struct(
        archive_override = tags.archive_override + _mark_dev_tags(tags_dev.archive_override),
        config = tags.config + _mark_dev_tags(tags_dev.config),
        from_file = tags.from_file + _mark_dev_tags(tags_dev.from_file),
        gazelle_override = tags.gazelle_override + _mark_dev_tags(tags_dev.gazelle_override),
        gazelle_default_attributes = tags.gazelle_default_attributes + _mark_dev_tags(tags_dev.gazelle_default_attributes),
        module = tags.module + _mark_dev_tags(tags_dev.module),
        module_override = tags.module_override + _mark_dev_tags(tags_dev.module_override),
    )

def _mark_dev_tags(tags):
    marked = []
    for tag in tags:
        fields = {key: getattr(tag, key) for key in dir(tag) if not key.startswith("_")}
        fields["_is_dev_dependency"] = True
        marked.append(struct(**fields))
    return marked

def _mock_module_ctx_download(state, url, output, sha256, block, allow_fail):
    entry = state.case.downloads.get(url)
    if entry == None:
        result = struct(success = False, error = "no such file")
    elif sha256 and sha256 != entry.sha256:
        result = struct(success = False, error = "checksum mismatch")
    else:
        if output != None:
            _mock_module_ctx_file(state, output, entry.content)
        result = struct(success = True, sha256 = entry.sha256)
    if not allow_fail and not result.success:
        _mock_module_ctx_fail(state, result.error)
    return result if block else struct(wait = lambda: result)

# Output of commands that test cases don't need to include, since it would be
# the same for almost every one. A test case may still list any of these
# commands in its executions to override the output.
_DEFAULT_EXECUTIONS = {
    "go env -json GONOPROXY GOPRIVATE GOPROXY": json.encode({
        "GONOPROXY": "",
        "GOPRIVATE": "",
        "GOPROXY": "https://proxy.golang.org,direct",
    }),
    "go version": "go version go1.27rc3 darwin/arm64",
}

# Settings reported by 'go env' on the host, for those that go.env lacks.
# resolve_go_env reads them, like compute_env, outside 'env -i': the go command
# must see the host environment and 'go env -w' to report them.
_HOST_GO_ENV = {
    "GOPROXY": "https://proxy.golang.org,direct",
    "GOSUMDB": "sum.golang.org",
}

def _mock_module_ctx_execute(state, arguments, environment):
    if len(arguments) > 3 and arguments[0].endswith("/bin/go") and arguments[1:3] == ["env", "-json"]:
        return struct(
            return_code = 0,
            stdout = json.encode({name: _HOST_GO_ENV.get(name, "") for name in arguments[3:]}),
            stderr = "",
        )
    if len(environment) > 0:
        fail("test case {}: environment was not empty; expected all environment variables to be passed through 'env -i'".format(state.case.name))
    if len(arguments) < 3 or arguments[0] != "env" or arguments[1] != "-i":
        fail("test case {}: executions expected to start with 'env -i'".format(state.case.name))
    arguments = arguments[2:]
    env_arguments = []
    executed_env = {}
    goroot = ""
    for i, argument in enumerate(arguments):
        if "=" not in argument:
            arguments = arguments[i:]
            break
        k, _, v = argument.partition("=")
        executed_env[k] = v
        if k == "GOROOT":
            goroot = v
        if k not in ("GOROOT", "GOPATH", "GOCACHE"):
            env_arguments.append(argument)
    if arguments[0] == goroot + "/bin/go":
        arguments[0] = "go"

    cmd_without_env = " ".join(arguments)
    state.recorded_executions.append(struct(cmd = cmd_without_env, env = executed_env))
    cmd = " ".join(env_arguments + arguments)
    if cmd_without_env == "go version":
        # Test cases don't need to include this command, since it would be
        # the same for most, but they can override its output.
        return struct(
            return_code = 0,
            stdout = state.case.go_version_output or _DEFAULT_EXECUTIONS["go version"],
            stderr = "",
        )
    if cmd in state.executions:
        stdout = state.executions[cmd]
    elif cmd_without_env in state.executions:
        stdout = state.executions[cmd_without_env]
    elif cmd_without_env in _DEFAULT_EXECUTIONS:
        stdout = _DEFAULT_EXECUTIONS[cmd_without_env]
    else:
        fail("test case {}: command '{}' not included in test case".format(state.case.name, cmd))
    return struct(
        return_code = 0,
        stdout = stdout,
        stderr = "",
    )

def _mock_module_ctx_file(state, path, content):
    if hasattr(path, "_name"):
        # _mock_path
        filename = path._name
    elif type(path) == "Label":
        filename = _label_to_path(state.case.modules[0].name, path)
    elif type(path) == "string":
        filename = path
    else:
        fail("test case {}: can't read from file with value {} of unknown type {}".format(state.case.name, path, type(path)))
    state.files[filename] = content

def _mock_module_ctx_path(case, v):
    if type(v) == "struct" and hasattr(v, "_name"):
        # mock path, created with _mock_path. Return as-is.
        return v
    elif type(v) == "Label":
        default_repo_name = case.modules[0].name
        return _mock_path(case, _label_to_path(default_repo_name, v))
    elif type(v) == "string":
        return _mock_path(case, "./" + v)
    else:
        fail("test case {}: can't call module_ctx.path on value {} of unknown type {}".format(case.name, v, type(v)))

def _label_to_path(default_repo_name, label):
    repo_name = label.repo_name if label.repo_name else default_repo_name
    if label.package:
        return "./{}/{}/{}".format(repo_name, label.package, label.name)
    else:
        return "./{}/{}".format(repo_name, label.name)

def _mock_module_ctx_read(state, path):
    if hasattr(path, "_name"):
        # _mock_path
        filename = path._name
    elif type(path) == "Label":
        filename = _label_to_path(state.case.modules[0].name, path)
    else:
        fail("test case {}: can't read from file with value {} of unknown type {}".format(state.case.name, path, type(path)))
    if filename.endswith("/go.env"):
        # special case: mock @bazel_gazelle_go_repository_cache//:go.env
        # We'll get a label with mangled repo name, but we don't want to simulate
        # the mangling, so only match go.env here.
        return """\
GOROOT_LABEL=@go_sdk//:ROOT
GOPROXY=https://proxy.golang.org,direct
GOPRIVATE=
GONOPROXY=
""" + "".join(["{}={}\n".format(k, v) for k, v in state.cache_go_env.items()])
    if filename in state.files:
        # file written with module_ctx.file
        return state.files[filename]
    if filename in state.case.files:
        # file from test case
        return state.case.files[filename]
    fail("test case {}: file '{}' not included in test case".format(state.case.name, filename))

def _mock_path(case, name):
    # When we construct a path, we also need to construct every prefix that
    # could be accessed through dirname, which is syntactically accessed as
    # an attribute, not a method call. In Starlark, we don't have a way to
    # define a "getter" for dirname, so we just need to compute its value
    # ahead of time. No recursion, so we need to do this with a loop.
    if not name.startswith("./"):
        fail("name '{}' does not start with './'".format(name))
    parts = name[2:].split("/")
    path = _make_mock_path(case, ".", "", None, True, True)
    if len(parts) > 1:
        for part in parts[:-1]:
            path = _make_mock_path(
                case,
                name = path._name + "/" + part,
                basename = part,
                dirname = path,
                exists = True,
                is_dir = True,
            )
    if len(parts) > 0:
        path = _make_mock_path(
            case,
            name = name,
            basename = parts[-1],
            dirname = path,
            exists = name in case.files or name + "/" in case.files,
            is_dir = name + "/" in case.files,
        )
    return path

def _make_mock_path(case, name, basename, dirname, exists, is_dir):
    return struct(
        _name = name,
        basename = basename,
        dirname = dirname,
        exists = exists,
        is_dir = is_dir,
        get_child = lambda *relative_paths: _mock_path(case, "/".join([name] + list(relative_paths))),
        readdir = lambda: fail("unimplemented"),
        realpath = None,  # unimplemented
    )

def _mock_module_ctx_declare_repo(state, rule, *, name, **kwargs):
    if name in state.repos:
        fail("test case {}: repo '{}' declared multiple times".format(state.case.name, name))

    # Mock paths are relative to the test directory. Match the converter's
    # /test prefix for absolute paths reported by Go in slow mode.
    local_path = kwargs.get("local_path")
    if local_path and not local_path.startswith("/"):
        kwargs["local_path"] = "/test/" + local_path.removeprefix("./")
    state.repos[name] = struct(name = name, **kwargs)

def _mock_module_ctx_extension_metadata(*, root_module_direct_deps = None, root_module_direct_dev_deps = None, **kwargs):
    return struct(
        root_module_direct_deps = root_module_direct_deps if root_module_direct_deps != None else [],
        root_module_direct_dev_deps = root_module_direct_dev_deps if root_module_direct_dev_deps != None else [],
        reproducible = kwargs.get("reproducible", False),
        facts = kwargs.get("facts", {}),
    )

def _tags_empty(tags):
    return (
        len(tags.archive_override) == 0 and
        len(tags.config) == 0 and
        len(tags.from_file) == 0 and
        len(tags.gazelle_override) == 0 and
        len(tags.gazelle_default_attributes) == 0 and
        len(tags.module) == 0 and
        len(tags.module_override) == 0
    )

def _struct_to_dict(s):
    return {key: getattr(s, key) for key in dir(s)}

def _assert_messages_contain_substrings(case_expect, actual_messages, expected_substrings, expr):
    case_expect.that_collection(
        actual_messages,
        expr = expr,
    ).contains_exactly_predicates([
        _message_contains_substring(substring)
        for substring in expected_substrings
    ]).in_order()

def _message_contains_substring(substring):
    return matching.custom(
        'contains "{}"'.format(substring),
        lambda message: substring in message,
    )
