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

// generate_gazelle_binary_languages is a tool invoked by gazelle_binary
// to generate a .go file containing a list of language extensions.
// The generated list is compatible with either cmd/gazelle or
// v2/cmd/gazelle. It uses the v2 extension type; v1 extensions use
// a compatibility adapter.
//
// -compiler is the Go compiler from the target toolchain. -o is the output
// .go file. Direct callers pass -manifest in place of positional archives.
// The JSON manifest contains v1 and v2 language packages and an extensions
// array. Each package has importpath, importmap and file (export archive).
//
// An extension may declare either function:
//
//	// v1
//	import "github.com/bazelbuild/bazel-gazelle/language"
//	func NewLanguage() language.Language
//
//	// v2
//	import "github.com/bazel-contrib/bazel-gazelle/v2/language"
//	func NewV2() language.Language
//
// When both functions are provided, v2 is preferred.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/template"
)

type archive struct {
	ImportPath string
	ImportMap  string
	File       string
}

func (a archive) importConfig() string {
	return fmt.Sprintf("importmap %s=%s\npackagefile %s=%s\n", a.ImportPath, a.ImportMap, a.ImportMap, a.File)
}

type manifest struct {
	V1, V2     archive
	Extensions []archive
}

type extension struct {
	ImportPath string
	CompatWrap bool // true for v1 extensions
}

func main() {
	if wd := os.Getenv("BUILD_WORKING_DIRECTORY"); wd != "" {
		if err := os.Chdir(wd); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	}

	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("generate_gazelle_binary_languages", flag.ContinueOnError)
	outPath := flags.String("o", "", "output .go file name")
	compiler := flags.String("compiler", "", "target SDK compiler")
	manifestPath := flags.String("manifest", "", "JSON manifest of configured archives")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("positional archives are no longer supported. Use -compiler and list packages in -manifest")
	}
	if *outPath == "" || *compiler == "" || *manifestPath == "" {
		return errors.New("-o, -compiler and -manifest must be set")
	}

	data, err := os.ReadFile(*manifestPath)
	if err != nil {
		return err
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	if len(m.Extensions) == 0 {
		return errors.New("no language extensions in manifest")
	}

	dir, err := os.MkdirTemp("", "gazelle-languages")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	var extensions []extension
	for _, ext := range m.Extensions {
		v2, err := checkConstructor(*compiler, dir, ext, m.V2, "NewV2")
		if err != nil {
			return err
		}
		if !v2 {
			v1, err := checkConstructor(*compiler, dir, ext, m.V1, "NewLanguage")
			if err != nil {
				return err
			}
			if !v1 {
				return fmt.Errorf("package %s: no NewV2() or NewLanguage() function returning language.Language", ext.ImportPath)
			}
		}
		extensions = append(extensions, extension{ImportPath: ext.ImportPath, CompatWrap: !v2})
	}
	return os.WriteFile(*outPath, generateOutput(extensions), 0o666)
}

// Only the target compiler can read its export data as of Go 1.28. Check
// the exact signature and the call separately: assignment can infer type
// arguments for a generic function even when the generated call cannot.
// A function-valued variable can also pass both checks, but unlike a
// declared function it has an address and may be nil.
func checkConstructor(compiler, dir string, ext, lang archive, name string) (bool, error) {
	cfg := filepath.Join(dir, "importcfg")
	if err := os.WriteFile(cfg, []byte(ext.importConfig()+lang.importConfig()), 0o600); err != nil {
		return false, err
	}
	src := fmt.Sprintf(`package probe
import ext %q
import language %q
//line constructor.go:1:1
var _ func() language.Language = ext.%s
var _ = ext.%s()
//line address.go:1:1
var _ = &ext.%s
`, ext.ImportPath, lang.ImportPath, name, name, name)
	probe := filepath.Join(dir, "probe.go")
	if err := os.WriteFile(probe, []byte(src), 0o600); err != nil {
		return false, err
	}
	cmd := exec.Command(compiler, "-importcfg", cfg, "-l", "-o", filepath.Join(dir, "probe.a"), probe)
	out, err := cmd.CombinedOutput()
	if err == nil {
		// Taking the address succeeded, so this is a variable.
		return false, nil
	}

	// A declared constructor must fail only the address check. Propagate
	// import errors, unreadable archives and other compiler failures.
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		if match, ok := constructorResult(dir, string(out)); ok {
			return match, nil
		}
	}
	return false, fmt.Errorf("checking %s.%s: %w\n%s", ext.ImportPath, name, err, out)
}

func constructorResult(dir, output string) (match, ok bool) {
	// Go 1.26 prints the //line filename as written. Newer compilers
	// resolve it relative to the directory containing the probe.
	var mismatch, notAddressable bool
	for line := range strings.Lines(output) {
		if (mismatch || notAddressable) && strings.HasPrefix(line, "\t") {
			continue
		}
		line = strings.TrimPrefix(line, dir+string(filepath.Separator))
		switch {
		case strings.HasPrefix(line, "constructor.go:1:"), strings.HasPrefix(line, "constructor.go:2:"):
			mismatch = true
		case strings.HasPrefix(line, "address.go:1:"):
			notAddressable = true
		default:
			return false, false
		}
	}
	return notAddressable && !mismatch, mismatch || notAddressable
}

// Explicit aliases avoid guessing a package's declared name from its path.
const langsTemplate = `// Code generated by generate_gazelle_binary_languages; DO NOT EDIT.

package main

import (
{{- if .NeedCompat}}
	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
{{- end}}
	"github.com/bazel-contrib/bazel-gazelle/v2/language"

{{- range $i, $ext := .Extensions }}
	ext{{$i}} {{printf "%q" $ext.ImportPath}}
{{- end}}
)

func init() {
	languages = []language.Language{
{{- range $i, $ext := .Extensions}}
		{{if $ext.CompatWrap}}compat.LanguageV2(ext{{$i}}.NewLanguage()){{else}}ext{{$i}}.NewV2(){{end}},
{{- end}}
	}
}
`

type outputSpec struct {
	NeedCompat bool
	Extensions []extension
}

func generateOutput(extensions []extension) []byte {
	out := outputSpec{
		NeedCompat: slices.ContainsFunc(extensions, func(e extension) bool { return e.CompatWrap }),
		Extensions: extensions,
	}

	root := template.Must(template.New("langs").Parse(langsTemplate))

	buf := &bytes.Buffer{}
	if err := root.Execute(buf, out); err != nil {
		panic(fmt.Sprintf("template execution failed: %v", err))
	}
	return buf.Bytes()
}
