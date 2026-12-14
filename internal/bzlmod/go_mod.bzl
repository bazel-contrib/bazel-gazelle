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

"Helper functions for go_deps related to go.mod and go.sum files"

def go_sum_info(*, sum, go_sum_label = None):
    """
    Tracks a sum of a Go module's content

    Args:
        sum: the cryptographic sum, like "h1:...".
        go_sum_label: Label of the go.sum or go.work.sum file the sum came
            from. None if the sum came from a go_deps.module tag.

    Returns:
        A struct containing the arguments as fields.
    """
    return struct(
        sum = sum,
        go_sum_label = go_sum_label,
    )

def parse_go_sum(content, go_sum_label = None):
    """
    Parses sums of module content from a go.sum or go.work.sum file

    Lines with sums of go.mod files (with versions ending in "/go.mod") are
    skipped. We only need module content sums.

    Args:
        content: the content of the file.
        go_sum_label: Label of the file, stored in each go_sum_info.

    Returns:
        A list of ((importpath, version), go_sum_info) tuples, in file order.
    """
    entries = []
    saw_git_conflict = False
    for line in content.splitlines():
        if not line:
            continue
        if line.startswith("<<<<<<<") or line.startswith("=======") or line.startswith(">>>>>>>"):
            saw_git_conflict = True
            continue
        fields = [f for f in line.replace("\t", " ").split(" ") if f]
        if len(fields) != 3 or fields[1].endswith("/go.mod"):
            continue
        entries.append(((fields[0], fields[1]), go_sum_info(sum = fields[2], go_sum_label = go_sum_label)))
    if saw_git_conflict:
        print("""\
Warning: go.sum file contained git conflict markers. Consider adding \
'go.sum merge=union' to your .gitattributes file to resolve them \
automatically.""")

    return entries

def add_sums(module_ctx, sums, entries):
    """
    Adds sums to a dict, reporting conflicts with sums already there

    Args:
        module_ctx: the module context, used to report conflicts.
        sums: dict mapping (importpath, version) tuples to go_sum_info
            structs. Modified.
        entries: list of ((importpath, version), go_sum_info) tuples, as
            returned by parse_go_sum.
    """
    for key, info in entries:
        existing = sums.get(key)
        if existing == None:
            sums[key] = info
            continue
        if existing.sum == info.sum:
            continue
        importpath, version = key
        module_ctx.fail("""\
Conflicting sums for Go module {importpath}@{version}:
    {old_sum} from {old_source}
    {new_sum} from {new_source}
""".format(
            importpath = importpath,
            version = version,
            old_sum = existing.sum,
            old_source = _sum_source(existing),
            new_sum = info.sum,
            new_source = _sum_source(info),
        ))

def _sum_source(info):
    if info.go_sum_label == None:
        return "a go_deps.module tag"
    return str(info.go_sum_label)

def parse_go_work(module_ctx, go_work):
    """Reads and parses a go.work file

    Args:
        module_ctx: a https://bazel.build/rules/lib/module_ctx object.
        go_work: the go.work file, as a string, Label, or path accepted by
            module_ctx.read.

    Returns:
        A struct as returned by parse_go_work_content.
    """
    return parse_go_work_content(module_ctx.read(go_work), go_work)

def parse_go_mod(module_ctx, go_mod):
    """Reads and parses a go.mod file

    Args:
        module_ctx: a https://bazel.build/rules/lib/module_ctx object.
        go_mod: the go.mod file, as a string, Label, or path accepted by
            module_ctx.read.

    Returns:
        A struct as returned by parse_go_mod_content.
    """
    return parse_go_mod_content(module_ctx.read(go_mod), go_mod)

_GO_MOD_DIRECTIVES = ["module", "go", "toolchain", "godebug", "require", "exclude", "replace", "retract", "tool", "ignore"]

_GO_WORK_DIRECTIVES = ["go", "toolchain", "godebug", "use", "replace", "ignore"]

def parse_go_mod_content(content, path):
    """Parses a go.mod file

    See https://go.dev/ref/mod#go-mod-file. The result is structurally
    similar to the output of 'go mod edit -json', with lowercase snake_case
    struct fields instead of dict keys. Optional strings are None when absent,
    and lists are empty when absent. Only the fields used by go_deps are
    included; other directives are recognized but discarded.

    Args:
        content: the content of the file.
        path: the file as a string, Label, or path, used in error messages.

    Returns:
        A struct with fields:
            module: struct(path)
            go: the go directive version string, or None.
            require: list of struct(path, version, indirect).
            exclude: list of struct(path, version).
            replace: list of struct(old, new), each a struct(path, version).
            tool: list of struct(path).
    """
    state = _parse_mod_file(content, path, _GO_MOD_DIRECTIVES)
    if not state["module"]:
        fail("{}: expected a module directive".format(path))

    return struct(
        module = struct(path = state["module"]),
        go = state["go"],
        require = state["require"],
        exclude = state["exclude"],
        replace = state["replace"],
        tool = state["tool"],
    )

def parse_go_work_content(content, path):
    """Parses a go.work file

    See https://go.dev/ref/mod#go-work-file. The result is structurally
    similar to the output of 'go work edit -json', with the same conventions
    as parse_go_mod_content.

    Args:
        content: the content of the file.
        path: the file as a string, Label, or path, used in error messages.

    Returns:
        A struct with fields:
            go: the go directive version string, or None.
            use: list of struct(disk_path).
            replace: list of struct(old, new), each a struct(path, version).
    """
    state = _parse_mod_file(content, path, _GO_WORK_DIRECTIVES)
    return struct(
        go = state["go"],
        use = state["use"],
        replace = state["replace"],
    )

def _parse_mod_file(content, path, directives):
    # Valid directive values understood by this parser never contain tabs or
    # carriage returns, so we can simplify the parsing below by canonicalizing
    # whitespace upfront.
    content = content.replace("\t", " ").replace("\r", " ")

    state = {
        "module": None,
        "go": None,
        "require": [],
        "exclude": [],
        "replace": [],
        "tool": [],
        "use": [],
    }

    current_directive = None
    for line_no, line in enumerate(content.splitlines(), 1):
        tokens, comment = _tokenize_line(line, path, line_no)
        if not tokens:
            continue

        if current_directive:
            if tokens[0] == ")":
                if len(tokens) > 1:
                    fail("{}:{}: unexpected token '{}' after ')'".format(path, line_no, tokens[1]))
                current_directive = None
            else:
                _parse_directive(state, current_directive, tokens, comment, path, line_no)
            continue

        if tokens[0] not in directives:
            fail("{}:{}: unexpected directive '{}'".format(path, line_no, tokens[0]))
        if len(tokens) == 1:
            fail("{}:{}: expected another token after '{}'".format(path, line_no, tokens[0]))

        # The 'go' and 'toolchain' directives only have single-line forms.
        if tokens[1] == "(" and tokens[0] not in ("go", "toolchain"):
            if len(tokens) > 2:
                fail("{}:{}: unexpected token '{}' after '('".format(path, line_no, tokens[2]))
            current_directive = tokens[0]
            continue

        _parse_directive(state, tokens[0], tokens[1:], comment, path, line_no)

    if current_directive:
        fail("{}: unterminated '{}' block".format(path, current_directive))

    return state

def _parse_directive(state, directive, tokens, comment, path, line_no):
    if directive == "module":
        if state["module"] != None:
            fail("{}:{}: unexpected second 'module' directive".format(path, line_no))
        if len(tokens) > 1:
            fail("{}:{}: unexpected token '{}' after '{}'".format(path, line_no, tokens[1], tokens[0]))
        state["module"] = tokens[0]
    elif directive == "go":
        if state["go"] != None:
            fail("{}:{}: unexpected second 'go' directive".format(path, line_no))
        if len(tokens) > 1:
            fail("{}:{}: unexpected token '{}' after '{}'".format(path, line_no, tokens[1], tokens[0]))
        state["go"] = tokens[0]
    elif directive == "require":
        if len(tokens) != 2:
            fail("{}:{}: expected module path and version in 'require' directive".format(path, line_no))
        state["require"].append(struct(
            path = tokens[0],
            version = tokens[1],
            indirect = comment != None and (comment == "indirect" or comment.startswith("indirect;")),
        ))
    elif directive == "exclude":
        if len(tokens) != 2:
            fail("{}:{}: expected module path and version in 'exclude' directive".format(path, line_no))
        state["exclude"].append(struct(
            path = tokens[0],
            version = tokens[1],
        ))
    elif directive == "replace":
        state["replace"].append(_parse_replace_directive(tokens, path, line_no))
    elif directive == "tool":
        if len(tokens) != 1:
            fail("{}:{}: expected package path in 'tool' directive".format(path, line_no))
        state["tool"].append(struct(path = tokens[0]))
    elif directive == "use":
        if len(tokens) != 1:
            fail("{}:{}: expected directory path in 'use' directive".format(path, line_no))
        state["use"].append(struct(disk_path = tokens[0]))

    # Other directives (toolchain, godebug, retract, ignore) are not needed.

def _parse_replace_directive(tokens, path, line_no):
    # pattern: old_path [old_version] => new_path [new_version]
    if len(tokens) >= 3 and tokens[1] == "=>":
        old, new = tokens[:1], tokens[2:]
    elif len(tokens) >= 4 and tokens[2] == "=>":
        old, new = tokens[:2], tokens[3:]
    else:
        fail("{}:{}: expected '=>' in 'replace' directive".format(path, line_no))
    if len(new) > 2:
        fail("{}:{}: unexpected token '{}' in 'replace' directive".format(path, line_no, new[2]))

    return struct(
        old = struct(path = old[0], version = old[1] if len(old) > 1 else None),
        new = struct(path = new[0], version = new[1] if len(new) > 1 else None),
    )

def _tokenize_line(line, path, line_no):
    tokens = []
    r = line
    for _ in range(len(line)):
        r = r.strip()
        if not r:
            break

        if r[0] == "`":
            end = r.find("`", 1)
            if end == -1:
                fail("{}:{}: unterminated raw string".format(path, line_no))

            tokens.append(r[1:end])
            r = r[end + 1:]

        elif r[0] == "\"":
            value = ""
            escaped = False
            found_end = False
            for pos in range(1, len(r)):
                c = r[pos]

                if escaped:
                    value += c
                    escaped = False
                    continue

                if c == "\\":
                    escaped = True
                    continue

                if c == "\"":
                    found_end = True
                    break

                value += c

            if not found_end:
                fail("{}:{}: unterminated interpreted string".format(path, line_no))

            tokens.append(value)
            r = r[pos + 1:]

        elif r.startswith("//"):
            # A comment always ends the current line
            return tokens, r[len("//"):].strip()

        else:
            token, _, r = r.partition(" ")
            tokens.append(token)

    return tokens, None
