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
// -o must be set to the output file path.
//
// -importpath must be set for each extension, followed by -src for each of
// its source files. A package may have either a v1 or v2 signature:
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
//
// Source files excluded by build constraints are ignored, as are cgo files if
// cgo is disabled. This is evaluated using -tags and the GOOS, GOARCH, and
// CGO_ENABLED environment variables.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"
)

const (
	v1LanguagePkg = "github.com/bazelbuild/bazel-gazelle/language"
	v2LanguagePkg = "github.com/bazel-contrib/bazel-gazelle/v2/language"
	v2CompatPkg   = "github.com/bazel-contrib/bazel-gazelle/v2/compat"
)

type extensionSources struct {
	importPath string
	srcs       []string
}

type extension struct {
	ImportPath string
	PkgName    string
	LocalName  string
	FuncName   string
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
	var outPath, tags string
	var extSources []extensionSources
	flags.StringVar(&outPath, "o", "", "output .go file name")
	flags.StringVar(&tags, "tags", "", "comma-separated list of build tags")
	flags.Func("importpath", "import path of an extension (may be repeated)", func(importPath string) error {
		extSources = append(extSources, extensionSources{importPath: importPath})
		return nil
	})
	flags.Func("src", "source file of the extension set with the last -importpath (may be repeated)", func(src string) error {
		if len(extSources) == 0 {
			return errors.New("-importpath must be set first")
		}
		ext := &extSources[len(extSources)-1]
		ext.srcs = append(ext.srcs, src)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return err
	}
	if outPath == "" {
		return fmt.Errorf("-o must be set")
	}
	if len(extSources) == 0 {
		return fmt.Errorf("-importpath must be set")
	}

	buildCtx := build.Default
	if tags != "" {
		buildCtx.BuildTags = strings.Split(tags, ",")
	}

	pkgNameCounts := map[string]int{
		"language": 1,
		"compat":   1,
	}
	extensions := make([]extension, 0, len(extSources))
	var errs []error
	for _, es := range extSources {
		pkg, err := loadPackage(buildCtx, es)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		ext, err := makeExtension(pkg, pkgNameCounts)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		extensions = append(extensions, ext)
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	content := generateOutput(extensions)
	return os.WriteFile(outPath, content, 0o666)
}

// loadPackage type-checks the package-level declarations in an extension's
// source files. It ignores function bodies, and it doesn't know any imported
// type other than language.Language. That's enough to find the constructor.
//
// We can't get this information from the compiled package. Since Go 1.28, only
// the compiler can read the export data that it writes.
func loadPackage(buildCtx build.Context, ext extensionSources) (*types.Package, error) {
	fset := token.NewFileSet()
	var files []*ast.File
	for _, src := range ext.srcs {
		if filepath.Ext(src) != ".go" {
			continue
		}
		dir, base := filepath.Split(src)
		if match, err := buildCtx.MatchFile(dir, base); err != nil {
			return nil, err
		} else if !match {
			continue
		}
		file, err := parser.ParseFile(fset, src, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if !buildCtx.CgoEnabled && importsC(file) {
			continue
		}
		files = append(files, file)
	}

	conf := types.Config{
		IgnoreFuncBodies: true,
		Importer:         languageImporter{},
		// Continue after errors. There's one for each import that
		// languageImporter doesn't know. The compiler reports actual errors.
		Error: func(error) {},
	}
	pkg, _ := conf.Check(ext.importPath, fset, files, nil)
	return pkg, nil
}

// importsC returns whether file uses cgo.
func importsC(file *ast.File) bool {
	return slices.ContainsFunc(file.Imports, func(spec *ast.ImportSpec) bool {
		return spec.Path.Value == `"C"`
	})
}

// languageImporter imports packages that only contain the v1 or v2 Language
// type, without its methods.
type languageImporter struct{}

func (languageImporter) Import(path string) (*types.Package, error) {
	if path != v1LanguagePkg && path != v2LanguagePkg {
		return nil, fmt.Errorf("package %s is not available", path)
	}
	pkg := types.NewPackage(path, "language")
	typeName := types.NewTypeName(token.NoPos, pkg, "Language", nil)
	types.NewNamed(typeName, types.NewInterfaceType(nil, nil), nil)
	pkg.Scope().Insert(typeName)
	pkg.MarkComplete()
	return pkg, nil
}

func makeExtension(pkg *types.Package, pkgNameCounts map[string]int) (extension, error) {
	pkgPath := pkg.Path()
	ext := extension{
		ImportPath: pkgPath,
		PkgName:    pkg.Name(),
		LocalName:  uniquePackageName(pkg.Name(), pkgNameCounts),
	}

	if fn := findLanguageFunc(pkg, "NewV2", v2LanguagePkg); fn != nil {
		ext.FuncName = "NewV2"
		return ext, nil
	}
	if fn := findLanguageFunc(pkg, "NewLanguage", v1LanguagePkg); fn != nil {
		ext.FuncName = "NewLanguage"
		ext.CompatWrap = true
		return ext, nil
	}
	return ext, fmt.Errorf("package %s: no NewV2() or NewLanguage() function returning language.Language", pkgPath)
}

func uniquePackageName(name string, pkgNameCounts map[string]int) string {
	for {
		pkgNameCounts[name]++
		if pkgNameCounts[name] == 1 {
			return name
		}
		uniqueName := fmt.Sprintf("%s_%d", name, pkgNameCounts[name])
		if pkgNameCounts[uniqueName] == 0 {
			pkgNameCounts[uniqueName] = 1
			return uniqueName
		}
	}
}

func findLanguageFunc(pkg *types.Package, name, langPkgPath string) *types.Func {
	obj := pkg.Scope().Lookup(name)
	if obj == nil {
		return nil
	}
	fn, ok := obj.(*types.Func)
	if !ok || !isLanguageConstructor(fn, langPkgPath) {
		return nil
	}
	return fn
}

func isLanguageConstructor(fn *types.Func, langPkgPath string) bool {
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Params().Len() != 0 || sig.Results().Len() != 1 {
		return false
	}
	named, ok := sig.Results().At(0).Type().(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	if obj.Pkg() == nil {
		return false
	}
	return obj.Name() == "Language" && obj.Pkg().Path() == langPkgPath
}

const langsTemplate = `// Code generated by generate_gazelle_binary_languages; DO NOT EDIT.

package main

import (
{{- if .NeedCompat}}
	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
{{- end}}
	"github.com/bazel-contrib/bazel-gazelle/v2/language"

{{- range .Extensions }}
	{{if ne .LocalName .PkgName}}{{printf "%s %q" .LocalName .ImportPath}}{{else}}{{printf "%q" .ImportPath}}{{end}}
{{- end}}
)

func init() {
	languages = []language.Language{
{{- range .Extensions}}
		{{if .CompatWrap}}compat.LanguageV2({{.LocalName}}.{{.FuncName}}()){{else}}{{.LocalName}}.{{.FuncName}}(){{end}},
{{- end}}
	}
}
`

type outputSpec struct {
	NeedCompat bool
	Extensions []extension
}

type importSpec struct {
	PkgName    string
	LocalName  string
	ImportPath string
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
