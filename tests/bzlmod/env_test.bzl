"""Unit tests for //internal:env.bzl"""

load("@bazel_skylib//lib:unittest.bzl", "asserts", "unittest")
load("//internal:env.bzl", "compute_env", "host_network_env", "host_vcs_env", "resolve_go_env", "write_go_env_file")

# Settings reported by the mocked 'go env', as the go command computes them
# from the host environment and 'go env -w'.
_GO_ENV = {
    "GOAUTH": "netrc",
    "GOCACHE": "/home/user/.cache/go-build",
    "GOMODCACHE": "/home/user/go/pkg/mod",
    "GONOPROXY": "corp.example.com/*",
    "GONOSUMDB": "corp.example.com/*",
    "GOPATH": "/home/user/go",
    "GOPRIVATE": "corp.example.com/*",
    "GOPROXY": "https://proxy.example.com,direct",
    "GOSUMDB": "off",
}

_ENVIRON = {
    "GOFLAGS": "-mod=vendor",
    "HOME": "/home/user",
    "HTTPS_PROXY": "http://proxy.example.com:3128",
    "PATH": "/usr/bin",
    "SSL_CERT_FILE": "/etc/ssl/ca.pem",
}

def _mock_ctx(environ, go_env, os_name = "linux", sdk_allowed = True, files = {}, getenv_calls = None):  # type: (dict[str, str], dict[str, str], str, bool, dict[str, str], list[str] | None) -> struct
    """Mocks the parts of repository_ctx that compute_env and resolve_go_env use.

    Args:
        environ: the host environment.
        go_env: the settings reported by 'go env'.
        os_name: the value of repository_ctx.os.name.
        sdk_allowed: whether the caller may resolve a path in the Go SDK or
            run the go command. A path in the SDK repo materializes all of it.

    Returns:
        a struct that can be passed to compute_env or resolve_go_env.
    """

    def execute(arguments, environment = {}, **_kwargs):  # type: (list[str], dict[str, str], **Any) -> struct
        if not sdk_allowed:
            fail("unexpected command without the Go SDK: {}".format(arguments))
        if arguments[1:3] != ["env", "-json"]:
            fail("unexpected command: {}".format(arguments))

        # A go.mod file in the working directory must not select a toolchain.
        if environment.get("GOTOOLCHAIN") != "local":
            fail("'go env' ran without GOTOOLCHAIN=local")
        return struct(
            return_code = 0,
            stdout = json.encode({name: go_env.get(name, "") for name in arguments[3:]}),
            stderr = "",
        )

    def path(label):  # type: (Any) -> struct
        value = str(label)
        if value.startswith("/") or ":/" in value:
            return struct(_name = value, exists = value in files, dirname = struct(_name = value.rpartition("/")[0]))
        if str(label).endswith("go.env"):
            return struct(_name = "/cache/go.env", dirname = struct(_name = "/cache"))
        if not sdk_allowed:
            fail("unexpected path in the Go SDK: {}".format(label))
        return struct(_name = "/sdk/ROOT", dirname = struct(_name = "/sdk"))

    def getenv(name, default = None):  # type: (str, str | None) -> str | None
        if getenv_calls != None:
            getenv_calls.append(name)
        return environ.get(name, default)

    return struct(
        os = struct(name = os_name, environ = environ),
        getenv = getenv,
        execute = execute,
        path = path,
        watch = lambda _path: None,
        read = lambda path, watch = "auto": files[path._name],
    )

def _compute_env_test_impl(ctx):  # type: (ctx) -> list
    env = unittest.begin(ctx)

    # Without a host cache, compute_env neither resolves the Go SDK nor runs
    # 'go env'. Under remote execution with the remote repo contents cache,
    # the SDK then stays off the host unless a rule runs the go command.
    # resolve_go_env reads the download settings in each such rule.
    asserts.equals(
        env,
        {
            "GOROOT_LABEL": str(Label("@go_sdk//:ROOT")),
            "GOTOOLCHAIN": "local",
        },
        compute_env(_mock_ctx(_ENVIRON, _GO_ENV, sdk_allowed = False), go_sdk_name = "@go_sdk"),
    )

    # Explicit settings are kept, GONOPROXY and GONOSUMDB follow an explicit
    # GOPRIVATE, and other variables can still be inherited.
    asserts.equals(
        env,
        {
            "GONOPROXY": "example.com/*",
            "GONOSUMDB": "example.com/*",
            "GOPRIVATE": "example.com/*",
            "GOROOT_LABEL": str(Label("@go_sdk//:ROOT")),
            "GOTOOLCHAIN": "local",
            "PATH": "/usr/bin",
        },
        compute_env(
            _mock_ctx(_ENVIRON, _GO_ENV, sdk_allowed = False),
            go_sdk_name = "@go_sdk",
            go_env = {"GOPRIVATE": "example.com/*"},
            go_env_inherit = ["PATH"],
        ),
    )

    # A host cache needs 'go env' for its directories. The download settings
    # are still left to resolve_go_env. Nothing is taken from the host
    # environment directly: HTTP proxy and TLS settings are not persisted,
    # and neither is PATH.
    asserts.equals(
        env,
        {
            "GOCACHE": "/home/user/.cache/go-build",
            "GOMODCACHE": "/home/user/go/pkg/mod",
            "GOPATH": "/home/user/go",
            "GOROOT": "/sdk",
            "GOROOT_LABEL": str(Label("@go_sdk//:ROOT")),
            "GOTOOLCHAIN": "local",
        },
        compute_env(
            _mock_ctx(_ENVIRON | {"GO_REPOSITORY_USE_HOST_CACHE": "1"}, _GO_ENV),
            go_sdk_name = "@go_sdk",
        ),
    )

    actual = compute_env(
        _mock_ctx({"GO_REPOSITORY_USE_HOST_MODCACHE": "1"}, _GO_ENV, sdk_allowed = False),
        go_sdk_name = "@go_sdk",
    )
    asserts.false(env, "GOMODCACHE" in actual)
    asserts.false(env, "GOROOT" in actual)

    return unittest.end(env)

compute_env_test = unittest.make(_compute_env_test_impl)

def _host_network_env_test_impl(ctx):
    env = unittest.begin(ctx)

    # Only HTTP proxy and TLS settings are passed through to the go command.
    asserts.equals(
        env,
        {
            "HTTPS_PROXY": "http://proxy.example.com:3128",
            "SSL_CERT_FILE": "/etc/ssl/ca.pem",
        },
        host_network_env(_ENVIRON),
    )
    asserts.equals(env, {}, host_network_env({}))

    return unittest.end(env)

host_network_env_test = unittest.make(_host_network_env_test_impl)

def _host_vcs_env_test_impl(ctx):
    env = unittest.begin(ctx)

    vcs = {
        "GIT_CONFIG": "/etc/gitconfig",
        "GIT_CONFIG_COUNT": "1",
        "GIT_CONFIG_GLOBAL": "/home/user/.gitconfig",
        "GIT_CONFIG_KEY_0": "url.ssh://git@example.com/.insteadOf",
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_CONFIG_SYSTEM": "/etc/gitconfig",
        "GIT_CONFIG_VALUE_0": "https://example.com/",
        "GIT_SSH": "/usr/bin/ssh",
        "GIT_SSH_COMMAND": "ssh -o BatchMode=yes",
        "GIT_SSL_CAINFO": "/etc/ssl/git-ca.pem",
        "SSH_AUTH_SOCK": "/tmp/ssh-agent.sock",
    }
    asserts.equals(
        env,
        vcs | {"HOME": "/home/user", "PATH": "/usr/bin"},
        host_vcs_env(_ENVIRON | vcs | {
            "GIT_CONFIG_KEY_1": "beyond.count",
            "GIT_CONFIG_VALUE_1": "ignored",
        }),
    )
    asserts.equals(
        env,
        {"GIT_CONFIG_COUNT": "0"},
        host_vcs_env({
            "GIT_CONFIG_COUNT": "0",
            "GIT_CONFIG_KEY_0": "ignored",
            "GIT_CONFIG_VALUE_0": "ignored",
        }),
    )

    return unittest.end(env)

host_vcs_env_test = unittest.make(_host_vcs_env_test_impl)

def _resolve_go_env_test_impl(ctx):
    env = unittest.begin(ctx)

    cache_env = {"GOPROXY": "https://proxy.example.com,direct"}
    resolved = {
        "GOCACHE": "/cache/gocache",
        "GOPATH": "/cache",
        "GOPROXY": "https://proxy.example.com,direct",
    }

    # On other platforms, Go falls back to /tmp, so no temporary directory is
    # needed.
    asserts.equals(
        env,
        resolved,
        resolve_go_env(_mock_ctx({}, _GO_ENV), cache_env, "/cache/go.env"),
    )

    # On Windows, the command gets a temporary directory in the cache repo,
    # like GOCACHE. The host environment must not be consulted.
    for environ in [{}, {"TMP": "C:/Temp", "TEMP": "C:/Temp"}]:
        asserts.equals(
            env,
            resolved | {"TEMP": "/cache/tmp", "TMP": "/cache/tmp"},
            resolve_go_env(
                _mock_ctx(environ, _GO_ENV, os_name = "windows 11"),
                cache_env,
                "/cache/go.env",
            ),
        )

    # Like GOPATH and GOCACHE, a setting from go.env wins, for both variables.
    for temp_var in ["TMP", "TEMP"]:
        asserts.equals(
            env,
            resolved | {"TEMP": "D:/tmp", "TMP": "D:/tmp"},
            resolve_go_env(
                _mock_ctx({}, _GO_ENV, os_name = "windows 11"),
                cache_env | {temp_var: "D:/tmp"},
                "/cache/go.env",
            ),
        )

    # A rule that is about to run the go command reads each download setting
    # that go.env lacks from 'go env', so 'go env -w' is honored. An explicit
    # setting in go.env wins.
    asserts.equals(
        env,
        {
            "GOAUTH": "netrc",
            "GOCACHE": "/cache/gocache",
            "GONOPROXY": "corp.example.com/*",
            "GONOSUMDB": "corp.example.com/*",
            "GOPATH": "/cache",
            "GOPRIVATE": "corp.example.com/*",
            "GOPROXY": "https://mirror.example.com",
            "GOROOT": "/sdk",
            "GOROOT_LABEL": "@go_sdk//:ROOT",
            "GOSUMDB": "off",
            "GOTOOLCHAIN": "local",
        },
        resolve_go_env(
            _mock_ctx({}, _GO_ENV),
            {
                "GOPROXY": "https://mirror.example.com",
                "GOROOT_LABEL": "@go_sdk//:ROOT",
                "GOTOOLCHAIN": "local",
            },
            "/cache/go.env",
        ),
    )

    return unittest.end(env)

resolve_go_env_test = unittest.make(_resolve_go_env_test_impl)

def _module_cache_file_test_impl(ctx):  # type: (ctx) -> list
    env = unittest.begin(ctx)
    written = {}
    settings = {"GOMODCACHE": "/host/pkg/mod", "GOTOOLCHAIN": "local"}
    write_go_env_file(struct(file = lambda path, content: written.update({path: content})), settings)
    asserts.false(env, "GOMODCACHE" in written["go.env"])
    asserts.equals(env, "/host/pkg/mod", settings["GOMODCACHE"])
    for flag in ["GO_REPOSITORY_USE_HOST_MODCACHE", "GO_REPOSITORY_USE_HOST_CACHE"]:
        watches = []
        compute_env(
            _mock_ctx({flag: "1"}, _GO_ENV, getenv_calls = watches),
            go_sdk_name = "@go_sdk",
        )
        for name in [flag, "GOMODCACHE", "GOPATH", "GOENV"]:
            asserts.true(env, name in watches)
        watches = []
        resolved = resolve_go_env(
            _mock_ctx({flag: "1"}, _GO_ENV | {"GOMODCACHE": "/sdk/default/pkg/mod"}, getenv_calls = watches),
            {"GOROOT_LABEL": "@go_sdk//:ROOT"},
            "/cache/go.env",
        )
        asserts.equals(env, "/sdk/default/pkg/mod", resolved["GOMODCACHE"])
        for name in [flag, "GOMODCACHE", "GOPATH", "GOENV"]:
            asserts.false(env, name in watches)
    resolved = resolve_go_env(
        _mock_ctx({"GO_REPOSITORY_USE_HOST_CACHE": "1"}, _GO_ENV | {"GOMODCACHE": ""}),
        {"GOROOT_LABEL": "@go_sdk//:ROOT"},
        "/cache/go.env",
    )
    asserts.false(env, "GOMODCACHE" in resolved)
    return unittest.end(env)

module_cache_file_test = unittest.make(_module_cache_file_test_impl)

def env_test_suite(name):  # type: (str) -> None
    unittest.suite(
        name,
        module_cache_file_test,
        compute_env_test,
        host_network_env_test,
        host_vcs_env_test,
        resolve_go_env_test,
    )
