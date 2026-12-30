"""
Utility functions for writing go_deps_test cases.

A test case is a .bzl file in //tests/bzlmod/go_deps that assigns a
JSON string to a global variable named TEST. We use JSON because Starlark
can parse it, and we can use a separate program to convert it to/from
an actual directory where we can run build commands.

Each test case has the following fields:

- name: name of the test case, should match the file name
- modules: a list of Bazel modules (must have at least one element). The data
  here roughly matches what you'd see in module_ctx.modules.
  - name: the name of the module
  - is_root: true for the first module
  - no_go_deps_usage: optional, true if the module does not use the go_deps
    extension at all. Bazel does not include such modules in
    module_ctx.modules, and neither does the test harness. The module still
    exists in the test case, for example, as the root module, whose files are
    referenced by labels like "@@root//:go.mod".
  - tags: a set of go_deps tags. Each field corresponds to a tag like module
    or from_file. Each value is a list of dicts, the attributes for each tag.
  - tags_dev: optional set of go_deps tags with the same schema as tags,
    used when go_deps is loaded with 'dev_dependency = True'.
  - tags_isolate: optional set of go_deps tags with the same schema as tags,
    used when go_deps is loaded with 'isolate = True'.
- files: a dict of files. Keys are paths of the form "./module_name/file".
  Values are file contents.
- downloads: optional dict mapping URLs that go_deps may download to objects with
  "content" (file body) and "sha256" (hex SHA-256 of the content). Downloads of
  other URLs fail, as they would for a module version that the proxy doesn't have.
- facts: optional dict of facts recorded by a previous evaluation of go_deps,
  as passed to module_ctx.facts.
- executions: optional dict mapping go_deps instance names to dicts of command
  strings to expected stdout from mocked module_ctx.execute calls. The "main"
  key is for the un-isolated go_deps instance. Additional keys have the form
  "<module_name>_isolate" for isolated instances. Command strings omit the
  leading "env -i" wrapper and use "go" instead of the GOROOT path to the go
  binary.
- go_version_output: optional string returned as the stdout of the mocked
  'go version' command. Defaults to a release version.
- want: object mapping go_deps instance names to expected output objects.
  The "main" key is for the un-isolated go_deps instance. Additional keys have
  the form "<module_name>_isolate" for isolated instances. Each value has:
  - repos: list of repos that go_deps is expected to declare. Each element is a
    dict of expected attributes. It's not an error if a declared repo or
    attributes are omitted from this list.
  - root_module_direct_deps: list of repo names passed to extension metadata as
    root_module_direct_deps.
  - root_module_direct_dev_deps: list of repo names passed to extension metadata
    as root_module_direct_dev_deps.
  - downloads: optional list of URLs that go_deps is expected to download,
    in any order. Omit to allow any downloads.
  - facts: optional dict of facts expected to be passed to extension metadata.
    Omit to allow any facts.
  - print: optional list of substrings expected to appear in messages passed to
    module_ctx.print, in order. Every printed message must be listed here.
  - fail: optional list of substrings expected to appear in messages passed to
    module_ctx.fail, in order. If fail was called and this field is omitted,
    the test fails.

See //tests/bzlmod/go_deps:README.md for instructions on authoring tests.
"""

def parse_go_deps_test_case(s):
    """
    Parses a JSON test case spec into a test case struct.

    Args:
        s: JSON string describing the test case. Default values are applied
            to all fields after decoding.
    """
    d = json.decode(s)
    root_name = d["modules"][0]["name"]
    return struct(
        name = d["name"],
        modules = [_parse_module(m, root_name) for m in d["modules"]],
        files = d.get("files", {}),
        downloads = {
            url: _parse_download_entry(entry)
            for url, entry in d.get("downloads", {}).items()
        },
        facts = d.get("facts", {}),
        executions = d.get("executions", {}),
        go_version_output = d.get("go_version_output", ""),
        want = {
            key: _parse_want(value)
            for key, value in d["want"].items()
        },
    )

def _parse_download_entry(d):
    return struct(
        content = d["content"],
        sha256 = d["sha256"],
    )

def _parse_want(d):
    return struct(
        repos = [_parse_want_repo(w) for w in d.get("repos", [])],
        root_module_direct_deps = d.get("root_module_direct_deps", []),
        root_module_direct_dev_deps = d.get("root_module_direct_dev_deps", []),
        downloads = d.get("downloads"),
        facts = d.get("facts"),
        print = d.get("print", []),
        fail = d.get("fail", []),
    )

def _parse_module(d, root_name):
    return struct(
        name = d["name"],
        is_root = d.get("is_root", False),
        no_go_deps_usage = d.get("no_go_deps_usage", False),
        version = d.get("version", ""),
        tags = _parse_tags(d.get("tags", {}), root_name),
        tags_dev = _parse_tags(d.get("tags_dev", {}), root_name),
        tags_isolate = _parse_tags(d.get("tags_isolate", {}), root_name),
    )

def _parse_tags(d, root_name):
    return struct(
        archive_override = [_parse_archive_override_tag(t) for t in d.get("archive_override", [])],
        config = [_parse_config_tag(t) for t in d.get("config", [])],
        from_file = [_parse_from_file_tag(t, root_name) for t in d.get("from_file", [])],
        gazelle_override = [_parse_gazelle_override_tag(t) for t in d.get("gazelle_override", [])],
        gazelle_default_attributes = [_parse_gazelle_default_attributes_tag(t) for t in d.get("gazelle_default_attributes", [])],
        module = [_parse_module_tag(t) for t in d.get("module", [])],
        module_override = [_parse_module_override_tag(t) for t in d.get("module_override", [])],
    )

def _apply_tag_defaults(d, defaults):
    """Returns a struct with all tag attributes set, like a real module extension tag."""
    attrs = {}
    for key, default in defaults.items():
        if key in d:
            attrs[key] = d[key]
        else:
            attrs[key] = default
    return struct(**attrs)

def _parse_archive_override_tag(d):
    return _apply_tag_defaults(d, {
        "path": None,
        "urls": [],
        "strip_prefix": "",
        "sha256": "",
        "patches": [],
        "patch_strip": 0,
        "patch_cmds": [],
    })

def _parse_config_tag(d):
    return _apply_tag_defaults(d, {
        "checks": "warning",
        "check_direct_dependencies": "",
        "go_env": {},
        "go_env_inherit": [],
        "debug_mode": False,
        "version_selection": "slow_correct",
    })

def _parse_label(label, root_name):
    # Bazel gives the main repo an empty name.
    repo, _, target = label.partition("//")
    name = repo.lstrip("@")
    return Label("@@{}//{}".format("" if name == root_name else name, target))

def _parse_from_file_tag(d, root_name):
    d = dict(d)
    go_mod = d.get("go_mod")
    go_work = d.get("go_work")
    if type(go_mod) == "string":
        d["go_mod"] = _parse_label(go_mod, root_name)
    if type(go_work) == "string":
        d["go_work"] = _parse_label(go_work, root_name)
    return _apply_tag_defaults(d, {
        "go_mod": None,
        "go_work": None,
        "fail_on_version_conflict": False,
    })

def _parse_gazelle_default_attributes_tag(d):
    return _apply_tag_defaults(d, {
        "build_file_generation": "on",
        "build_extra_args": [],
        "directives": [],
    })

def _parse_gazelle_override_tag(d):
    return _apply_tag_defaults(d, {
        "path": None,
        "build_file_generation": "on",
        "build_extra_args": [],
        "directives": [],
    })

def _parse_module_tag(d):
    return _apply_tag_defaults(d, {
        "path": None,
        "version": None,
        "sum": "",
        "indirect": False,
        "build_naming_convention": "",
        "build_file_proto_mode": "",
        "local_path": "",
    })

def _parse_module_override_tag(d):
    return _apply_tag_defaults(d, {
        "path": None,
        "patches": [],
        "patch_strip": [],
        "patch_cmds": [],
        "repo_name": "",
    })

def _parse_want_repo(d):
    return struct(**d)
