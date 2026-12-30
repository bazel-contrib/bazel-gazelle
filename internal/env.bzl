# Copyright 2026 The Bazel Authors. All rights reserved.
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

"""Functions for computing environment varibles when invoking Go tools."""

load(
    ":common.bzl",
    "executable_extension",
    "path_str",
    "watch",
)

# Settings that the go command reads when it downloads modules or verifies
# their checksums. They may be set in the host environment or, with
# 'go env -w', in Go's configuration file, so 'go env' is the only reliable
# source for their effective values.
GO_DOWNLOAD_SETTINGS = [
    # keep sorted
    "GOAUTH",
    "GONOPROXY",
    "GONOSUMDB",
    "GOPRIVATE",
    "GOPROXY",
    "GOSUMDB",
]

# Host environment variables that configure how the go command reaches the
# module proxy and the checksum database: HTTP proxies and TLS certificates.
# Go doesn't manage them, so 'go env' can't report them, and they may be
# absolute paths, so they can't be written to go.env, which must stay
# relocatable. See host_network_env.
NETWORK_HOST_SETTINGS = [
    # keep sorted
    "HTTPS_PROXY",
    "HTTP_PROXY",
    "NO_PROXY",
    "SSL_CERT_DIR",
    "SSL_CERT_FILE",
    "http_proxy",
    "https_proxy",
    "no_proxy",
]

# Host VCS settings forwarded to go commands; see host_vcs_env.
VCS_HOST_SETTINGS = [
    # keep sorted
    "GIT_CONFIG",
    "GIT_CONFIG_COUNT",
    "GIT_CONFIG_GLOBAL",
    "GIT_CONFIG_NOSYSTEM",
    "GIT_CONFIG_SYSTEM",
    "GIT_SSH",
    "GIT_SSH_COMMAND",
    "GIT_SSL_CAINFO",
    "HOME",
    "PATH",
    "SSH_AUTH_SOCK",
]

def compute_env(
        ctx,  # type: repository_ctx | module_ctx
        *,
        go_sdk_name = None,  # type: str | None
        go_sdk_info = {},  # type: dict[str, str]
        go_env = {},  # type: dict[str, str]
        go_env_inherit = []):  # type: (list[str]) -> dict[str, str]
    """
    Computes the environment to use for Go toolchain invocations

    The Go SDK is resolved and 'go env' runs here only for the full host cache.
    The host module cache is located without materializing the SDK. A
    path in the Go SDK repo materializes all of it, and a build whose
    go_repository repos come from the repo contents cache doesn't otherwise
    need it. Go's own settings that affect module downloads
    (GO_DOWNLOAD_SETTINGS) are not stored here: resolve_go_env reads them in
    each rule that runs the go command, unless go.env sets them explicitly.

    Args:
        ctx: a repository_ctx or module_ctx, giving access to the host environment.
        go_sdk_name: a string or None, the name of the go_sdk repo to use, used in Bzlmod mode.
            When set, must start with '@' or '@@' indicating whether it is canonical.
        go_sdk_info: map from repo name to "goos_goarch" platform or "host", used in WORKSPACE mode.
        go_env: map from environment variable names to values, explicit settings.
        go_env_inherit: list of environment variable names to inherit from the host environment.

    Returns:
        a dict of environment variable settings.
    """

    if go_sdk_name:
        if not go_sdk_name.startswith("@"):
            fail("go_sdk_name '{}' must start with '@' or '@@' indicating whether it is canonical".format(go_sdk_name))
        go_sdk_label = Label(go_sdk_name + "//:ROOT")
    else:
        host_platform = _detect_host_platform(ctx)
        matches = [
            name
            for name, platform in go_sdk_info.items()
            if host_platform == platform or platform == "host"
        ]
        if len(matches) > 1:
            fail('gazelle found more than one suitable Go SDK ({}). Specify which one to use with gazelle_dependencies(go_sdk = "go_sdk").'.format(", ".join(matches)))
        if len(matches) == 0:
            fail('gazelle could not find a Go SDK. Specify which one to use with gazelle_dependencies(go_sdk = "go_sdk").')
        go_sdk_label = Label("@" + matches[0] + "//:ROOT")

    go_path = ""  # default: the cache repo itself; recomputed by read_go_env_file()
    go_cache = ""  # default: <cache repo>/gocache; recomputed by read_go_env_file()
    go_mod_cache = ""
    go_root = None
    host_env = {}
    if ctx.getenv("GO_REPOSITORY_USE_HOST_CACHE") == "1":
        go_root = path_str(ctx.path(go_sdk_label).dirname)
        go_tool = go_root + "/bin/go" + executable_extension(ctx)
        host_env = _run_go_env(ctx, go_tool, ["GOPATH", "GOCACHE", "GOMODCACHE"])
    if ctx.getenv("GO_REPOSITORY_USE_HOST_MODCACHE") == "1":
        go_mod_cache = _host_go_mod_cache(ctx)
        if not go_mod_cache:
            fail("GOMODCACHE must be set when GO_REPOSITORY_USE_HOST_MODCACHE is enabled.")
    if ctx.getenv("GO_REPOSITORY_USE_HOST_CACHE") == "1":
        go_mod_cache = host_env.get("GOMODCACHE")
        go_path = host_env.get("GOPATH")
        if not go_mod_cache and not go_path:
            fail("GOPATH or GOMODCACHE must be set when GO_REPOSITORY_USE_HOST_CACHE is enabled.")
        go_cache = host_env.get("GOCACHE")
        if not go_cache or go_cache == "off":
            fail("GOCACHE must be set when GO_REPOSITORY_USE_HOST_CACHE is enabled.")

    cache_env = {
        # Store GOROOT as an absolute path and GOROOT_LABEL as a label to the
        # SDK repo's ROOT file. When we write a go.env file, GOROOT is omitted;
        # when we read a go.env file, GOROOT is computed from GOROOT_LABEL.
        # This avoids a class of staleness issues, both with and without repo
        # content caches.
        "GOROOT_LABEL": str(go_sdk_label),

        # Since Go v1.21.0, set GOTOOLCHAIN to "local" to use the current toolchain
        # of the Go SDK. This is required to avoid `go mod download` commands
        # download and use another Go toolchain according to the user’s environment
        # default file (GOENV, managed by `go env -w` and `go env -u`).
        #
        # See https://go.dev/doc/toolchain for more info.
        #
        # TODO(#1858): Find a way to retrieve this value when the host's Go SDK is used and avoid to override it.
        "GOTOOLCHAIN": "local",
    }
    if go_root:
        cache_env["GOROOT"] = go_root
    if go_path:
        cache_env["GOPATH"] = go_path
    if go_cache:
        cache_env["GOCACHE"] = go_cache
    if go_mod_cache:
        cache_env["GOMODCACHE"] = go_mod_cache

    cache_env.update(resolve_env(
        ctx,
        direct = go_env,
        inherit = go_env_inherit,
        reserved = ["GOPATH", "GOROOT", "GOCACHE", "GOMODCACHE", "GOTOOLCHAIN"],
    ))

    return cache_env

def _host_go_mod_cache(ctx):  # type: (repository_ctx | module_ctx) -> str
    """Returns the go command's GOMODCACHE without running it.

    Running 'go env' needs the Go SDK on disk, and resolving the SDK's path
    forces Bazel to materialize the whole SDK repo even when it comes from the
    remote repo contents cache. This follows the go command's own lookup:
    the environment, then the 'go env -w' file, then GOPATH, then ~/go.
    """
    value = ctx.getenv("GOMODCACHE")
    if value:
        return value
    file_env = _read_goenv_file(ctx)
    if file_env.get("GOMODCACHE"):
        return file_env["GOMODCACHE"]
    windows = ctx.os.name.startswith("windows")
    go_path = ctx.getenv("GOPATH") or file_env.get("GOPATH", "")
    if go_path:
        first = go_path.split(";" if windows else ":")[0]
        if first:
            return first + "/pkg/mod"
    home = ctx.getenv("USERPROFILE" if windows else "HOME")
    if not home:
        return ""
    return home + "/go/pkg/mod"

def _read_goenv_file(ctx):  # type: (repository_ctx | module_ctx) -> dict[str, str]
    """Parses the file 'go env -w' writes; see os.UserConfigDir."""
    path = ctx.getenv("GOENV")
    if path == "off":
        return {}
    if not path:
        if ctx.os.name.startswith("windows"):
            base = ctx.getenv("APPDATA")
        elif ctx.os.name == "mac os x":
            home = ctx.getenv("HOME")
            base = home + "/Library/Application Support" if home else ""
        else:
            base = ctx.getenv("XDG_CONFIG_HOME")
            if not base:
                home = ctx.getenv("HOME")
                base = home + "/.config" if home else ""
        if not base:
            return {}
        path = base + "/go/env"

    # Reject relative POSIX paths before ctx.path resolves them against the repo
    # directory (repository_ctx) or rejects them (module_ctx).
    if not ctx.os.name.startswith("windows") and not path.startswith("/"):
        return {}
    goenv = ctx.path(path)
    watch(ctx, goenv)
    if not goenv.exists:
        return {}
    env = {}
    for line in ctx.read(goenv).splitlines():
        key, sep, value = line.partition("=")
        if sep and key.strip() in ("GOMODCACHE", "GOPATH"):
            env[key.strip()] = value.strip()
    return env

def host_network_env(environ):
    """
    Returns the host's HTTP proxy and TLS settings for running the go command.

    go_deps and go_repository pass these through whenever the go command may
    download modules or verify checksums. Unlike GO_DOWNLOAD_SETTINGS, they
    are not persisted in go.env: SSL_CERT_FILE and SSL_CERT_DIR are absolute
    paths, and go.env must stay relocatable so that it can be shared between
    users. Reading them from environ rather than ctx.getenv also avoids
    invalidating every go_repository when a shell sets a different proxy or
    certificate bundle, which doesn't change what the go command computes.

    Args:
        environ: the host environment, usually ctx.os.environ.

    Returns:
        A dict of environment variable settings.
    """
    return {k: environ[k] for k in NETWORK_HOST_SETTINGS if k in environ}

def host_vcs_env(environ):
    """
    Returns the host's VCS settings for running the go command.

    Forwarded by go_deps and go_repository so Go can locate and configure VCS
    tools for direct fetches without persisting host paths in go.env.

    Args:
        environ: the host environment, usually ctx.os.environ.

    Returns:
        A dict of environment variable settings.
    """
    env = {k: environ[k] for k in VCS_HOST_SETTINGS if k in environ}

    # https://git-scm.com/docs/git-config/2.47.0#Documentation/git-config.txt-GITCONFIGCOUNT
    count = environ.get("GIT_CONFIG_COUNT")
    if count:
        if not count.isdigit():
            fail("GIT_CONFIG_COUNT has to be a non-negative integer")
        count = int(count)
        for i in range(count):
            for name in ("GIT_CONFIG_KEY_%d" % i, "GIT_CONFIG_VALUE_%d" % i):
                if name not in environ:
                    fail("%s is not defined as an environment variable, but you asked for GIT_CONFIG_COUNT=%d" % (name, count))
                env[name] = environ[name]

    return env

def write_go_env_file(ctx, env_dict):  # type: (repository_ctx, dict[str, str]) -> None
    """Writes a go.env file that can be read by Go or read_go_env_file"""
    env_dict = dict(env_dict)
    go_mod_cache = env_dict.pop("GOMODCACHE", "")
    ctx.file("gomodcache", go_mod_cache)
    env_content = "\n".join([
        "{k}='{v}'\n".format(k = k, v = v)
        for k, v in env_dict.items()
        if k != "GOROOT"  # avoid writing absolute path; see compute_env
    ])
    ctx.file("go.env", env_content)

def resolve_env(ctx, direct = {}, inherit = [], reserved = []):
    """
    Builds an environment map from explicit values and host env passthroughs.

    Args:
        ctx: a module_ctx or repository_ctx.
        direct: dict of explicit settings for environment variables.
        inherit: list of environment variable names whose values should be taken
            from the host environment.
        reserved: list of environment variable names that must not be set by
            either direct or inherit.

    Returns:
        A dict of environment variable settings.
    """
    env = {}
    reserved_keys = {key: True for key in reserved}
    inherited_keys = {}
    for key, value in direct.items():
        if key in reserved_keys:
            fail("{} cannot be set in go_env".format(key))
        env[key] = value

    for key in inherit:
        if key in inherited_keys:
            continue
        inherited_keys[key] = True
        if key in reserved_keys:
            fail("{} cannot be set in go_env_inherit".format(key))
        if key in env:
            fail("{} cannot be set in both go_env and go_env_inherit".format(key))

        # Repository rules invalidate if the underlying host environment changes.
        value = ctx.getenv(key, None)
        if value != None:
            env[key] = value

    # If GONOPROXY and GONOSUMDB are not explicitly set, copy them from GOPRIVATE,
    # as 'go env' does internally. This lets us just look at those variables.
    for key in "GONOPROXY", "GONOSUMDB":
        if key not in env and "GOPRIVATE" in env:
            env[key] = env["GOPRIVATE"]

    return env

def _run_go_env(ctx, go_tool, vars):
    """
    Runs 'go env' to find Go's opinion on what an environment variable should be

    Args:
        ctx: a repository_ctx or module_ctx, giving access to the host environment.
        go_tool: path to the go binary
        vars: list of environment variable names to check, like GOROOT

    Returns:
        A dict mapping environment variable names to values.
    """

    # Watch the go_tool and environment variables since they affect the output.
    watch(ctx, go_tool)
    for var in vars:
        ctx.getenv(var)

    # go_repository runs this after it extracts an archive into the working
    # directory. Don't let a go.mod file there select another toolchain.
    res = ctx.execute(
        [go_tool, "env", "-json"] + vars,
        environment = {"GOTOOLCHAIN": "local"},
    )
    if res.return_code:
        fail("failed to read go environment: " + res.stderr)
    return json.decode(res.stdout)

def read_go_env_file(ctx, env_path, cache_dir_file = None):
    """
    Reads a go.env file, resolving labels to absolute paths as needed.

    Two repos have go.env files. Make sure to read the correct one!
    - @bazel_gazelle_go_repository_cache: used by go_repository_tools and by
      go_repository in WORKSPACE mode. Can only be configured in WORKSPACE mode
      via gazelle_dependencies.
    - @bazel_gazelle_go_repository_config: used by go_repository repos created
      by go_deps. Can be configured with go_deps.config.go_env and
      go_env_inherit.

    Args:
        ctx: a repository_ctx or module_ctx.
        env_path: path, label, or string for the go.env file to read.
        cache_dir_file: optional path, label, or string for a file within
            @bazel_gazelle_go_repository_cache. GOPATH and GOCACHE default to
            this repo's directory when unset in env_path, and TMP and TEMP on
            Windows to its tmp subdirectory. Defaults to env_path.

    Returns:
        A dict of environment variables, ready for execution. Do not write to
        a file, since it contains absolute paths.
    """
    env = parse_go_env_file(ctx, env_path)
    if cache_dir_file == None:
        cache_dir_file = env_path
    return resolve_go_env(ctx, env, cache_dir_file)

def parse_go_env_file(ctx, env_path):
    """
    Reads a go.env file without resolving labels or applying defaults.

    Unlike the result of read_go_env_file, the returned settings contain no
    absolute paths and may be written to another go.env file.

    Args:
        ctx: a repository_ctx or module_ctx.
        env_path: path, label, or string for the go.env file to read.

    Returns:
        A dict of environment variables as written in the file.
    """
    contents = ctx.read(env_path)
    env = {}
    lines = contents.splitlines()
    for line in lines:
        line = line.strip()
        if line == "" or line.startswith("#"):
            continue
        k, sep, v = line.partition("=")
        if sep == "":
            fail("failed to parse cache environment")
        env[k] = v.strip("'")
    return env

def resolve_go_env(ctx, env, cache_dir_file):  # type: (repository_ctx | module_ctx, dict[str, str], Any) -> dict[str, str]
    """
    Prepares Go environment settings read from a go.env file for execution.

    Args:
        ctx: a repository_ctx or module_ctx.
        env: a dict of environment variables, as returned by
            parse_go_env_file. Not modified.
        cache_dir_file: path, label, or string for a file within
            @bazel_gazelle_go_repository_cache. GOPATH and GOCACHE default to
            this repo's directory when unset in env. On Windows, TMP and TEMP
            default to its tmp subdirectory.

    Returns:
        A dict of environment variables, ready for execution. Do not write to
        a file, since it contains absolute paths.
    """
    env = dict(env)

    # Resolve the GOROOT label (see _go_repository_cache_impl) to an absolute
    # path and register a dependency by doing so.
    if env.get("GOROOT_LABEL"):
        env["GOROOT"] = path_str(ctx.path(Label(env["GOROOT_LABEL"])).dirname)

    # compute_env doesn't store GO_DOWNLOAD_SETTINGS, so that the cache repo
    # doesn't need the Go SDK. Read each one that go.env doesn't set
    # explicitly from 'go env', which honors 'go env -w'. GOROOT was resolved
    # above, so the SDK is already needed here.
    missing = [key for key in GO_DOWNLOAD_SETTINGS if key not in env]
    if missing and env.get("GOROOT"):
        go_tool = env["GOROOT"] + "/bin/go" + executable_extension(ctx)
        env.update(_run_go_env(ctx, go_tool, missing))
    cache_dir = path_str(ctx.path(cache_dir_file).dirname)
    if "GOMODCACHE" not in env:
        cache_path = ctx.path(cache_dir + "/gomodcache")
        if cache_path.exists:
            value = ctx.read(cache_path, watch = "no").strip()
            if value:
                env["GOMODCACHE"] = value
    env.setdefault("GOPATH", cache_dir)
    env.setdefault("GOCACHE", cache_dir + "/gocache")

    # Without TMP and TEMP, as under --experimental_strict_repo_env, Go on
    # Windows falls back to USERPROFILE and then to the Windows directory,
    # which is not writable. Go reads TMP before TEMP, so one setting goes to
    # both.
    if ctx.os.name.startswith("windows"):
        temp_dir = env.get("TMP") or env.get("TEMP") or cache_dir + "/tmp"
        env.setdefault("TMP", temp_dir)
        env.setdefault("TEMP", temp_dir)
    return env

# copied from rules_go. Keep in sync.
def _detect_host_platform(ctx):
    if ctx.os.name == "linux":
        host = "linux_amd64"
        res = ctx.execute(["uname", "-p"])
        if res.return_code == 0:
            uname = res.stdout.strip()
            if uname == "s390x":
                host = "linux_s390x"
            elif uname == "i686":
                host = "linux_386"

        # uname -p is not working on Aarch64 boards
        # or for ppc64le on some distros
        res = ctx.execute(["uname", "-m"])
        if res.return_code == 0:
            uname = res.stdout.strip()
            if uname == "aarch64":
                host = "linux_arm64"
            elif uname == "armv6l":
                host = "linux_arm"
            elif uname == "armv7l":
                host = "linux_arm"
            elif uname == "ppc64le":
                host = "linux_ppc64le"

        # Default to amd64 when uname doesn't return a known value.

    elif ctx.os.name == "mac os x":
        host = "darwin_amd64"
        res = ctx.execute(["uname", "-m"])
        if res.return_code == 0:
            uname = res.stdout.strip()
            if uname == "arm64":
                host = "darwin_arm64"

    elif ctx.os.name.startswith("windows"):
        host = "windows_amd64"
    elif ctx.os.name == "freebsd":
        host = "freebsd_amd64"
    else:
        fail("Unsupported operating system: " + ctx.os.name)

    return host

# A default rule attribute defers reading the Go environment until analysis.
# Loading @gazelle//:def.bzl would otherwise evaluate the Go dependency graph,
# which can fail in modules that do not directly use Go or Gazelle.
GoEnvInfo = provider(fields = {"env": "Environment variables for Go tools."})

def _runner_env_impl(ctx):
    return [GoEnvInfo(env = ctx.attr.env)]

runner_env = rule(
    implementation = _runner_env_impl,
    attrs = {"env": attr.string_dict()},
)

def runner_env_build(files):
    """Returns the BUILD file exposing the generated environment to a runner."""
    return """load("{label}", "runner_env")
load(":go_env.bzl", "GO_ENV")

exports_files({files})

runner_env(
    name = "runner_env",
    env = GO_ENV,
    visibility = ["//visibility:public"],
)
""".format(label = str(Label("//internal:env.bzl")), files = repr(files))
