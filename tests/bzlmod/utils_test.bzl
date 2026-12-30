load("@bazel_skylib//lib:unittest.bzl", "asserts", "unittest")
load("//internal/bzlmod:utils.bzl", "module_name_from_repo_name", "with_replaced_or_new_fields")

def _module_name_from_repo_name_test_impl(ctx):
    env = unittest.begin(ctx)
    for repo_name, want in {
        "": "",
        "gazelle+": "gazelle",
        "gazelle+0.50.0": "gazelle",
        "gazelle~": "gazelle",
        "gazelle~0.50.0": "gazelle",
        "platforms": "platforms",
        "+go_deps+com_example": "",
        "gazelle++go_deps+com_example": "",
        "gazelle~~go_deps~com_example": "",
        "gazelle~0.50.0~go_deps~com_example": "",
        "_main~go_deps~com_example": "",
    }.items():
        asserts.equals(env, want, module_name_from_repo_name(repo_name))
    return unittest.end(env)

module_name_from_repo_name_test = unittest.make(_module_name_from_repo_name_test_impl)

_BEFORE_STRUCT = struct(
    direct = True,
    path = "github.com/bazelbuild/buildtools",
    version = "v0.0.0-20220531122519-a43aed7014c8",
)

_EXPECT_REPLACED_STRUCT = struct(
    direct = True,
    path = "github.com/bazelbuild/buildtools",
    replace = "path/to/add/replace",
    version = "v1.2.2",
)

def _with_replaced_or_new_fields_test_impl(ctx):
    env = unittest.begin(ctx)
    asserts.equals(env, _EXPECT_REPLACED_STRUCT, with_replaced_or_new_fields(
        _BEFORE_STRUCT,
        replace = "path/to/add/replace",
        version = "v1.2.2",
    ))
    return unittest.end(env)

with_replaced_or_new_fields_test = unittest.make(_with_replaced_or_new_fields_test_impl)

def utils_test_suite(name):
    unittest.suite(
        name,
        module_name_from_repo_name_test,
        with_replaced_or_new_fields_test,
    )
