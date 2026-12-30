/* Copyright 2018 The Bazel Authors. All rights reserved.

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

package golang

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	"github.com/bazelbuild/bazel-gazelle/internal/version"
)

// fileInfo holds information used to decide how to build a file. This
// information comes from the file's name, from package and import declarations
// (in .go files), and from +build and cgo comments.
type fileInfo struct {
	path string
	name string

	// ext is the type of file, based on extension.
	ext ext

	// packageName is the Go package name of a .go file, without the
	// "_test" suffix if it was present. It is empty for non-Go files.
	packageName string

	// hasMainFunction is true when packageName is "main" and a main function was
	// found in the file
	hasMainFunction bool

	// isTest is true if the file stem (the part before the extension)
	// ends with "_test.go". This is never true for non-Go files.
	isTest bool

	// isExternalTest is true when the file isTest and the original package
	// name ends with "_test"
	isExternalTest bool

	// imports is a list of packages imported by a file. It does not include
	// "C" or anything from the standard library.
	imports []string

	// embeds is a list of //go:embed patterns and their positions.
	embeds []fileEmbed

	// isCgo is true for .go files that import "C".
	isCgo bool

	// goos and goarch contain the OS and architecture suffixes in the filename,
	// if they were present.
	goos, goarch string

	// tags is a list of build tag lines. Each entry is the trimmed text of
	// a line after a "+build" prefix.
	tags *buildTags

	// cppopts, copts, cxxopts and clinkopts contain flags that are part
	// of CPPFLAGS, CFLAGS, CXXFLAGS, and LDFLAGS directives in cgo comments.
	cppopts, copts, cxxopts, clinkopts []*cgoTagsAndOpts

	// hasServices indicates whether a .proto file has service definitions.
	hasServices bool
}

// fileEmbed represents an individual go:embed pattern.
// A go:embed directive may contain multiple patterns. A pattern may match
// multiple files.
type fileEmbed struct {
	path string
	pos  token.Position
}

// optSeparator is a special character inserted between options that appeared
// together in a #cgo directive. This allows options to be split, modified,
// and escaped by other packages.
//
// It's important to keep options grouped together in the same string. For
// example, if we have "-framework IOKit" together in a #cgo directive,
// "-framework" shouldn't be treated as a separate string for the purposes of
// sorting and de-duplicating.
const optSeparator = "\x1D"

// ext indicates how a file should be treated, based on extension.
type ext int

const (
	// unknownExt is applied files that aren't buildable with Go.
	unknownExt ext = iota

	// goExt is applied to .go files.
	goExt

	// cExt is applied to C and C++ files.
	cExt

	// hExt is applied to header files. If cgo code is present, these may be
	// C or C++ headers. If not, they are treated as Go assembly headers.
	hExt

	// sExt is applied to Go assembly files, ending with .s.
	sExt

	// csExt is applied to other assembly files, ending with .S. These are built
	// with the C compiler if cgo code is present.
	csExt

	// protoExt is applied to .proto files.
	protoExt

	// pgoExt is applied to .pgo files, expected to be in a pprof format.
	// Currently, only "default.pgo" is supported. Other *.pgo files are ignored.
	pgoExt
)

// fileNameInfo returns information that can be inferred from the name of
// a file. It does not read data from the file.
func fileNameInfo(path_ string) fileInfo {
	name := filepath.Base(path_)
	nameExt := path.Ext(name)

	ext := unknownExt
	switch name[0] {
	case '.', '_':
	default:
		switch nameExt {
		case ".go":
			ext = goExt
		case ".c", ".cc", ".cpp", ".cxx", ".m", ".mm":
			ext = cExt
		case ".h", ".hh", ".hpp", ".hxx":
			ext = hExt
		case ".s":
			ext = sExt
		case ".S":
			ext = csExt
		case ".proto":
			ext = protoExt
		case ".pgo":
			ext = pgoExt
		}
	}

	// Determine test, goos, and goarch. This is intended to match the logic
	// in goodOSArchFile in go/build.
	var isTest bool
	var goos, goarch string

	toParse := name[:len(name)-len(nameExt)]
	if strings.HasSuffix(toParse, "_test") {
		isTest = ext == goExt
		toParse = toParse[:len(toParse)-len("_test")]
	}

	var segments [2]string
	n := 0
	for n < 2 {
		i := strings.LastIndex(toParse, "_")
		if i < 0 {
			break
		}
		segments[n] = toParse[i+1:]
		toParse = toParse[:i]
		n++
	}

	switch {
	case n == 2 && IsKnownOS(segments[1]) && IsKnownArch(segments[0]):
		goos = segments[1]
		goarch = segments[0]
	case n >= 1 && IsKnownOS(segments[0]):
		goos = segments[0]
	case n >= 1 && IsKnownArch(segments[0]):
		goarch = segments[0]
	}

	return fileInfo{
		path:   path_,
		name:   name,
		ext:    ext,
		isTest: isTest,
		goos:   goos,
		goarch: goarch,
	}
}

// otherFileInfo returns information about a non-.go file. It will parse
// part of the file to determine build tags. If the file can't be read, an
// error will be logged, and partial information will be returned.
func otherFileInfo(path string) fileInfo {
	info := fileNameInfo(path)
	if info.ext == unknownExt || info.ext == protoExt || info.ext == pgoExt {
		return info
	}

	tags, err := readTags(info.path)
	if err != nil {
		log.Printf("%s: error reading file: %v", info.path, err)
		return info
	}
	info.tags = tags
	return info
}

const goFileInitialReadSize = 8192

var goFileBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, goFileInitialReadSize)
		return &b
	},
}

// goHeaderComplete reports whether source already contains a Go top-level
// declaration keyword (const, type, var, func) after pf.End(), proving no
// further import declarations can appear later in the file.
func goHeaderComplete(fset *token.FileSet, pf *ast.File, source []byte) bool {
	tf := fset.File(pf.Package)
	if tf == nil {
		return false
	}
	endOff := tf.Offset(pf.End())
	if endOff < 0 || endOff >= len(source) {
		return false
	}
	rest := source[endOff:]
	sfset := token.NewFileSet()
	stf := sfset.AddFile("", sfset.Base(), len(rest))
	var s scanner.Scanner
	s.Init(stf, rest, nil, 0)
	for {
		_, tok, _ := s.Scan()
		switch tok {
		case token.SEMICOLON:
			continue
		case token.CONST, token.TYPE, token.VAR, token.FUNC:
			return true
		default:
			return false
		}
	}
}

func isGoASCIIIdentStart(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z') || b == '_'
}

func isGoASCIIIdent(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z') || ('0' <= b && b <= '9') || b == '_'
}

func skipGoWSAndComments(src []byte, i int) (int, bool, bool) {
	sawNL := false
	n := len(src)
	for i < n {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' {
			i++
			continue
		}
		if b == '\n' {
			sawNL = true
			i++
			continue
		}
		if b == '/' && i+1 < n {
			next := src[i+1]
			if next == '/' {
				i += 2
				for i < n && src[i] != '\n' {
					i++
				}
				if i < n {
					sawNL = true
					i++
				}
				continue
			}
			if next == '*' {
				i += 2
				closed := false
				for i+1 < n {
					if src[i] == '\n' {
						sawNL = true
					}
					if src[i] == '*' && src[i+1] == '/' {
						i += 2
						closed = true
						break
					}
					i++
				}
				if !closed {
					return i, sawNL, false
				}
				continue
			}
		}
		break
	}
	return i, sawNL, true
}

func matchGoKeyword(src []byte, i int, kw string) (int, bool) {
	end := i + len(kw)
	if end > len(src) {
		return i, false
	}
	for k := 0; k < len(kw); k++ {
		if src[i+k] != kw[k] {
			return i, false
		}
	}
	if end < len(src) && (isGoASCIIIdent(src[end]) || src[end] >= 0x80) {
		return i, false
	}
	return end, true
}

func scanGoASCIIIdent(src []byte, i int) (int, int, bool) {
	if i >= len(src) || !isGoASCIIIdentStart(src[i]) {
		return i, i, false
	}
	j := i + 1
	for j < len(src) && isGoASCIIIdent(src[j]) {
		j++
	}
	if (j < len(src) && src[j] >= 0x80) || token.Lookup(string(src[i:j])).IsKeyword() {
		return i, i, false
	}
	return i, j, true
}

func scanGoImportString(src []byte, i int) (string, int, bool) {
	n := len(src)
	if i >= n {
		return "", i, false
	}
	if src[i] == '"' {
		j := i + 1
		for j < n {
			b := src[j]
			if b == '"' {
				return string(src[i+1 : j]), j + 1, true
			}
			if b == '\\' || b < 0x20 || b >= 0x80 {
				return "", i, false
			}
			j++
		}
		return "", i, false
	}
	if src[i] == '`' {
		j := i + 1
		for j < n {
			b := src[j]
			if b == '`' {
				return string(src[i+1 : j]), j + 1, true
			}
			if b == '\r' {
				return "", i, false
			}
			j++
		}
		return "", i, false
	}
	return "", i, false
}

func consumeGoStmtTerm(src []byte, i int, allowRParen bool) (newI int, hitRParen bool, ok bool) {
	i, sawNL, ok := skipGoWSAndComments(src, i)
	if !ok {
		return i, false, false
	}
	if i < len(src) && src[i] == ';' {
		return i + 1, false, true
	}
	if allowRParen && i < len(src) && src[i] == ')' {
		return i + 1, true, true
	}
	if sawNL || i == len(src) {
		return i, false, true
	}
	return i, false, false
}

// parseGoHeaderFast extracts the package name and import paths with a zero-alloc
// byte scanner without building a token.FileSet or AST. It returns ok=false on
// cgo imports ("C"), non-ASCII identifiers, escaped import strings, or syntax
// edge cases so callers fall back to go/parser.ParseFile.
func parseGoHeaderFast(source []byte, truncated bool) (pkgName string, imports []string, importsEmbed bool, afterImportsOff int, ok bool) {
	if bytes.IndexByte(source, 0) >= 0 || !utf8.Valid(source) {
		return "", nil, false, 0, false
	}
	i, _, ok := skipGoWSAndComments(source, 0)
	if !ok {
		return "", nil, false, 0, false
	}
	i, ok = matchGoKeyword(source, i, "package")
	if !ok {
		return "", nil, false, 0, false
	}
	i, _, ok = skipGoWSAndComments(source, i)
	if !ok {
		return "", nil, false, 0, false
	}
	ps, pe, ok := scanGoASCIIIdent(source, i)
	if !ok {
		return "", nil, false, 0, false
	}
	pkgName = string(source[ps:pe])
	i, _, ok = consumeGoStmtTerm(source, pe, false)
	if !ok {
		return "", nil, false, 0, false
	}

	for {
		for {
			i, _, ok = skipGoWSAndComments(source, i)
			if !ok {
				return "", nil, false, 0, false
			}
			if i < len(source) && source[i] == ';' {
				return "", nil, false, 0, false
			}
			break
		}
		if i == len(source) {
			return pkgName, imports, importsEmbed, i, !truncated
		}
		nextI, isImp := matchGoKeyword(source, i, "import")
		if !isImp {
			break
		}
		i, _, ok = skipGoWSAndComments(source, nextI)
		if !ok || i >= len(source) {
			return "", nil, false, 0, false
		}
		if source[i] == '(' {
			i++
			for {
				for {
					i, _, ok = skipGoWSAndComments(source, i)
					if !ok {
						return "", nil, false, 0, false
					}
					if i < len(source) && source[i] == ';' {
						return "", nil, false, 0, false
					}
					break
				}
				if i >= len(source) {
					return "", nil, false, 0, false
				}
				if source[i] == ')' {
					i++
					i, _, ok = consumeGoStmtTerm(source, i, false)
					if !ok {
						return "", nil, false, 0, false
					}
					break
				}
				if source[i] == '.' {
					i++
					i, _, ok = skipGoWSAndComments(source, i)
					if !ok {
						return "", nil, false, 0, false
					}
				} else if isGoASCIIIdentStart(source[i]) {
					_, ae, aok := scanGoASCIIIdent(source, i)
					if !aok {
						return "", nil, false, 0, false
					}
					var sawNL bool
					i, sawNL, ok = skipGoWSAndComments(source, ae)
					if !ok || sawNL {
						return "", nil, false, 0, false
					}
				} else if source[i] >= 0x80 {
					return "", nil, false, 0, false
				}
				impPath, strEnd, sok := scanGoImportString(source, i)
				if !sok || impPath == "C" {
					return "", nil, false, 0, false
				}
				if impPath == "embed" {
					importsEmbed = true
				}
				imports = append(imports, impPath)
				var hitRParen bool
				i, hitRParen, ok = consumeGoStmtTerm(source, strEnd, true)
				if !ok {
					return "", nil, false, 0, false
				}
				if hitRParen {
					i, _, ok = consumeGoStmtTerm(source, i, false)
					if !ok {
						return "", nil, false, 0, false
					}
					break
				}
			}
		} else {
			if source[i] == '.' {
				i++
				i, _, ok = skipGoWSAndComments(source, i)
				if !ok {
					return "", nil, false, 0, false
				}
			} else if isGoASCIIIdentStart(source[i]) {
				_, ae, aok := scanGoASCIIIdent(source, i)
				if !aok {
					return "", nil, false, 0, false
				}
				var sawNL bool
				i, sawNL, ok = skipGoWSAndComments(source, ae)
				if !ok || sawNL {
					return "", nil, false, 0, false
				}
			} else if source[i] >= 0x80 {
				return "", nil, false, 0, false
			}
			impPath, strEnd, sok := scanGoImportString(source, i)
			if !sok || impPath == "C" {
				return "", nil, false, 0, false
			}
			if impPath == "embed" {
				importsEmbed = true
			}
			imports = append(imports, impPath)
			i, _, ok = consumeGoStmtTerm(source, strEnd, false)
			if !ok {
				return "", nil, false, 0, false
			}
		}
	}

	if _, isDecl := matchGoKeyword(source, i, "const"); isDecl {
		return pkgName, imports, importsEmbed, i, true
	}
	if _, isDecl := matchGoKeyword(source, i, "type"); isDecl {
		return pkgName, imports, importsEmbed, i, true
	}
	if _, isDecl := matchGoKeyword(source, i, "var"); isDecl {
		return pkgName, imports, importsEmbed, i, true
	}
	if _, isDecl := matchGoKeyword(source, i, "func"); isDecl {
		return pkgName, imports, importsEmbed, i, true
	}
	return "", nil, false, 0, false
}

func tokenPositionAt(filename string, src []byte, off int) token.Position {
	line := 1
	lastNL := -1
	for k := 0; k < off; k++ {
		if src[k] == '\n' {
			line++
			lastNL = k
		}
	}
	return token.Position{
		Filename: filename,
		Offset:   off,
		Line:     line,
		Column:   off - lastNL,
	}
}

func isGoNonSemiKeyword(ident []byte) bool {
	switch len(ident) {
	case 2:
		return string(ident) == "if" || string(ident) == "go"
	case 3:
		return string(ident) == "for" || string(ident) == "map" || string(ident) == "var"
	case 4:
		return string(ident) == "case" || string(ident) == "chan" || string(ident) == "else" || string(ident) == "func" || string(ident) == "goto" || string(ident) == "type"
	case 5:
		return string(ident) == "const" || string(ident) == "defer" || string(ident) == "range"
	case 6:
		return string(ident) == "import" || string(ident) == "select" || string(ident) == "struct" || string(ident) == "switch"
	case 7:
		return string(ident) == "default" || string(ident) == "package"
	case 9:
		return string(ident) == "interface"
	}
	return false
}

// scanEmbedsAndMain scans a Go file without building a token.FileSet or AST
// to extract //go:embed directives and detect top-level func main declarations.
func scanEmbedsAndMain(filename string, source []byte, startOff int, needMain, needEmbeds bool, lastEmbedOff int, info *fileInfo, logs *[]string) {
	const (
		funcNone = iota
		funcAfterKeyword
		funcInReceiver
		funcAfterReceiver
	)
	prevWasSemi := true
	insertSemi := false
	braceDepth := 0
	parenDepth := 0
	bracketDepth := 0
	funcState := funcNone

	n := len(source)
	i := startOff
	for i < n {
		if (!needMain || info.hasMainFunction) && (!needEmbeds || i > lastEmbedOff) {
			break
		}
		b := source[i]
		switch b {
		case ' ', '\t', '\r':
			i++
			continue
		case '\n':
			if insertSemi {
				prevWasSemi = true
				insertSemi = false
			}
			i++
			continue
		case ';':
			prevWasSemi = true
			insertSemi = false
			funcState = funcNone
			i++
			continue
		case '/':
			if i+1 < n && source[i+1] == '/' {
				lineStart := i
				i += 2
				for i < n && source[i] != '\n' {
					i++
				}
				if needEmbeds && i-lineStart >= len("//go:embed") && bytes.HasPrefix(source[lineStart:i], []byte("//go:embed")) {
					lineEnd := i
					if lineEnd > lineStart && source[lineEnd-1] == '\r' {
						lineEnd--
					}
					argStart := lineStart + len("//go:embed")
					for argStart < lineEnd && (source[argStart] == ' ' || source[argStart] == '\t') {
						argStart++
					}
					args := strings.TrimSpace(string(source[argStart:lineEnd]))
					// Match go/scanner's position adjustment: start of comment + whitespace count after "//go:embed".
					position := tokenPositionAt(filename, source, argStart-len("//go:embed"))
					embeds, err := parseGoEmbed(args, position)
					if err != nil {
						*logs = append(*logs, fmt.Sprintf("%v: parsing //go:embed directive: %v", position, err))
					} else {
						info.embeds = append(info.embeds, embeds...)
					}
				}
				continue
			}
			if i+1 < n && source[i+1] == '*' {
				i += 2
				sawNL := false
				for i+1 < n {
					if source[i] == '\n' {
						sawNL = true
					}
					if source[i] == '*' && source[i+1] == '/' {
						i += 2
						break
					}
					i++
				}
				if sawNL && insertSemi {
					prevWasSemi = true
					insertSemi = false
				}
				continue
			}
			prevWasSemi = false
			insertSemi = false
			funcState = funcNone
			i++
			continue
		case '"':
			i++
			for i < n {
				ch := source[i]
				i++
				if ch == '\\' && i < n {
					i++
				} else if ch == '"' || ch == '\n' {
					break
				}
			}
			prevWasSemi = false
			insertSemi = true
			funcState = funcNone
			continue
		case '`':
			i++
			for i < n && source[i] != '`' {
				i++
			}
			if i < n {
				i++
			}
			prevWasSemi = false
			insertSemi = true
			funcState = funcNone
			continue
		case '\'':
			i++
			for i < n {
				ch := source[i]
				i++
				if ch == '\\' && i < n {
					i++
				} else if ch == '\'' || ch == '\n' {
					break
				}
			}
			prevWasSemi = false
			insertSemi = true
			funcState = funcNone
			continue
		case '{':
			braceDepth++
			prevWasSemi = false
			insertSemi = false
			funcState = funcNone
			i++
			continue
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
			prevWasSemi = false
			insertSemi = true
			funcState = funcNone
			i++
			continue
		case '(':
			if needMain && !info.hasMainFunction && braceDepth == 0 && funcState == funcAfterKeyword {
				funcState = funcInReceiver
			} else if braceDepth == 0 && funcState != funcInReceiver {
				funcState = funcNone
			}
			parenDepth++
			prevWasSemi = false
			insertSemi = false
			i++
			continue
		case ')':
			if needMain && !info.hasMainFunction && braceDepth == 0 && funcState == funcInReceiver && parenDepth == 1 && bracketDepth == 0 {
				funcState = funcAfterReceiver
			} else if braceDepth == 0 && funcState != funcInReceiver {
				funcState = funcNone
			}
			if parenDepth > 0 {
				parenDepth--
			}
			prevWasSemi = false
			insertSemi = true
			i++
			continue
		case '[':
			bracketDepth++
			if braceDepth == 0 && funcState != funcInReceiver {
				funcState = funcNone
			}
			prevWasSemi = false
			insertSemi = false
			i++
			continue
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
			if braceDepth == 0 && funcState != funcInReceiver {
				funcState = funcNone
			}
			prevWasSemi = false
			insertSemi = true
			i++
			continue
		case '+', '-':
			if i+1 < n && source[i+1] == b {
				i += 2
				prevWasSemi = false
				insertSemi = true
				funcState = funcNone
				continue
			}
			prevWasSemi = false
			insertSemi = false
			funcState = funcNone
			i++
			continue
		}

		if isGoASCIIIdentStart(b) || b >= 0x80 {
			start := i
			i++
			for i < n && (isGoASCIIIdent(source[i]) || source[i] >= 0x80) {
				i++
			}
			ident := source[start:i]
			if needMain && !info.hasMainFunction && braceDepth == 0 {
				switch funcState {
				case funcNone:
					if parenDepth == 0 && bracketDepth == 0 && prevWasSemi && len(ident) == 4 && string(ident) == "func" {
						funcState = funcAfterKeyword
					}
				case funcAfterKeyword:
					if len(ident) == 4 && string(ident) == "main" {
						info.hasMainFunction = true
					}
					funcState = funcNone
				case funcAfterReceiver:
					if len(ident) == 4 && string(ident) == "main" {
						info.hasMainFunction = true
					}
					funcState = funcNone
				}
				if info.hasMainFunction && !needEmbeds {
					break
				}
			}
			prevWasSemi = false
			insertSemi = !isGoNonSemiKeyword(ident)
			continue
		}

		if '0' <= b && b <= '9' {
			i++
			for i < n && (isGoASCIIIdent(source[i]) || source[i] == '.') {
				if (source[i] == 'e' || source[i] == 'E' || source[i] == 'p' || source[i] == 'P') && i+1 < n && (source[i+1] == '+' || source[i+1] == '-') {
					i += 2
					continue
				}
				i++
			}
			prevWasSemi = false
			insertSemi = true
			if braceDepth == 0 && funcState != funcInReceiver {
				funcState = funcNone
			}
			continue
		}

		prevWasSemi = false
		insertSemi = false
		if braceDepth == 0 && funcState != funcInReceiver {
			funcState = funcNone
		}
		i++
	}
}

// goFileInfo returns information about a .go file. It will parse part of the
// file to determine the package name, imports, and build constraints.
// If the file can't be read, an error will be logged, and partial information
// will be returned.
// This function is intended to match go/build.Context.Import.
// TODD(#53): extract canonical import path
func goFileInfo(path, srcdir string) fileInfo {
	info, logs := goFileInfoWithLogs(path, srcdir)
	for _, msg := range logs {
		log.Print(msg)
	}
	return info
}

func goFileInfoWithLogs(path, srcdir string) (fileInfo, []string) {
	info := fileNameInfo(path)
	var logs []string

	f, err := os.Open(info.path)
	if err != nil {
		logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, err))
		return info, logs
	}
	defer f.Close()

	bufPtr := goFileBufPool.Get().(*[]byte)
	buf := *bufPtr
	defer goFileBufPool.Put(bufPtr)

	n, readErr := io.ReadFull(f, buf)
	truncated := false
	var source []byte
	switch readErr {
	case nil:
		source = buf[:n]
		truncated = true
	case io.EOF, io.ErrUnexpectedEOF:
		source = buf[:n]
	default:
		if fi, statErr := f.Stat(); statErr == nil && fi.IsDir() {
			info.ext = unknownExt
			return info, logs
		}
		logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, readErr))
		return info, logs
	}

	readRest := func() error {
		if !truncated {
			return nil
		}
		var full []byte
		if fi, statErr := f.Stat(); statErr == nil && fi.Size() > int64(n) && fi.Size() < 1<<30 {
			full = make([]byte, n, int(fi.Size())+1)
			copy(full, buf[:n])
		} else {
			full = append([]byte(nil), buf[:n]...)
		}
		rest, rerr := io.ReadAll(f)
		if rerr != nil {
			return rerr
		}
		full = append(full, rest...)
		source = full
		truncated = false
		return nil
	}

	importsEmbed := false
	afterPkgOff := 0
	pkgName, fastImports, fastEmbed, pkgOff, fastOK := parseGoHeaderFast(source, truncated)
	if !fastOK && truncated {
		if rerr := readRest(); rerr != nil {
			logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, rerr))
			return info, logs
		}
		pkgName, fastImports, fastEmbed, pkgOff, fastOK = parseGoHeaderFast(source, false)
	}
	if fastOK {
		info.packageName = pkgName
		if info.isTest && strings.HasSuffix(info.packageName, "_test") {
			info.packageName = info.packageName[:len(info.packageName)-len("_test")]
			info.isExternalTest = true
		}
		info.imports = fastImports
		importsEmbed = fastEmbed
		afterPkgOff = pkgOff
	} else {
		fset := token.NewFileSet()
		pf, err := parser.ParseFile(fset, info.path, source, parser.ImportsOnly|parser.ParseComments|parser.SkipObjectResolution)
		if truncated && (err != nil || !goHeaderComplete(fset, pf, source)) {
			if rerr := readRest(); rerr != nil {
				logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, rerr))
				return info, logs
			}
			fset = token.NewFileSet()
			pf, err = parser.ParseFile(fset, info.path, source, parser.ImportsOnly|parser.ParseComments|parser.SkipObjectResolution)
		}
		if err != nil {
			logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, err))
			return info, logs
		}

		info.packageName = pf.Name.Name
		if info.isTest && strings.HasSuffix(info.packageName, "_test") {
			info.packageName = info.packageName[:len(info.packageName)-len("_test")]
			info.isExternalTest = true
		}

		for _, decl := range pf.Decls {
			d, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, dspec := range d.Specs {
				spec, ok := dspec.(*ast.ImportSpec)
				if !ok {
					continue
				}
				quoted := spec.Path.Value
				impPath, err := strconv.Unquote(quoted)
				if err != nil {
					logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, err))
					continue
				}

				if impPath == "C" {
					if info.isTest {
						logs = append(logs, fmt.Sprintf("%s: warning: use of cgo in test not supported", info.path))
					}
					info.isCgo = true
					cg := spec.Doc
					if cg == nil && len(d.Specs) == 1 {
						cg = d.Doc
					}
					if cg != nil {
						if err := saveCgo(&info, srcdir, cg); err != nil {
							logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, err))
						}
					}
					continue
				}
				if impPath == "embed" {
					importsEmbed = true
				}
				info.imports = append(info.imports, impPath)
			}
		}
	}

	tags, err := readTagsFromContent(source)
	if err != nil {
		logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, err))
		return info, logs
	}
	info.tags = tags

	if importsEmbed || (!info.isTest && info.packageName == "main") {
		if truncated {
			if rerr := readRest(); rerr != nil {
				logs = append(logs, fmt.Sprintf("%s: error reading go file: %v", info.path, rerr))
				return info, logs
			}
		}
		needMain := !info.isTest && info.packageName == "main"
		lastEmbedOff := -1
		if importsEmbed {
			lastEmbedOff = bytes.LastIndex(source, []byte("//go:embed"))
		}
		needEmbeds := lastEmbedOff >= 0
		startOff := 0
		if !needEmbeds && afterPkgOff > 0 && afterPkgOff <= len(source) {
			startOff = afterPkgOff
		}
		if needMain && (!bytes.Contains(source[startOff:], []byte("main")) || !bytes.Contains(source[startOff:], []byte("func"))) {
			needMain = false
		}
		if needMain || needEmbeds {
			scanEmbedsAndMain(info.path, source, startOff, needMain, needEmbeds, lastEmbedOff, &info, &logs)
		}
	}

	return info, logs
}

// saveCgo extracts CFLAGS, CPPFLAGS, CXXFLAGS, and LDFLAGS directives
// from a comment above a "C" import. This is intended to match logic in
// go/build.Context.saveCgo.
func saveCgo(info *fileInfo, srcdir string, cg *ast.CommentGroup) error {
	text := cg.Text()
	for _, line := range strings.Split(text, "\n") {
		orig := line

		// Line is
		//	#cgo [GOOS/GOARCH...] LDFLAGS: stuff
		//
		line = strings.TrimSpace(line)
		if len(line) < 5 || line[:4] != "#cgo" || (line[4] != ' ' && line[4] != '\t') {
			continue
		}

		// #cgo (nocallback|noescape) <function name>
		if fields := strings.Fields(line); len(fields) == 3 && (fields[1] == "nocallback" || fields[1] == "noescape") {
			continue
		}

		// Split at colon.
		line, argstr, ok := strings.Cut(strings.TrimSpace(line[4:]), ":")
		if !ok {
			return fmt.Errorf("%s: invalid #cgo line: %s", info.path, orig)
		}

		// Parse tags and verb.
		f := strings.Fields(line)
		if len(f) < 1 {
			return fmt.Errorf("%s: invalid #cgo line: %s", info.path, orig)
		}

		cond, verb := f[:len(f)-1], f[len(f)-1]
		tags, err := matchAuto(cond)
		if err != nil {
			return err
		}

		// Parse options.
		opts, err := splitQuoted(argstr)
		if err != nil {
			return fmt.Errorf("%s: invalid #cgo line: %s", info.path, orig)
		}

		for i, opt := range opts {
			if opt, ok = expandSrcDir(opt, srcdir); !ok {
				return fmt.Errorf("%s: malformed #cgo argument: %s", info.path, orig)
			}
			opts[i] = opt
		}
		joinedStr := strings.Join(opts, optSeparator)

		// Add tags to appropriate list.
		switch verb {
		case "CPPFLAGS":
			info.cppopts = append(info.cppopts, &cgoTagsAndOpts{tags, joinedStr})
		case "CFLAGS":
			info.copts = append(info.copts, &cgoTagsAndOpts{tags, joinedStr})
		case "CXXFLAGS":
			info.cxxopts = append(info.cxxopts, &cgoTagsAndOpts{tags, joinedStr})
		case "FFLAGS":
			// TODO: Add support
			return fmt.Errorf("%s: unsupported #cgo verb: %s", verb, info.path)
		case "LDFLAGS":
			info.clinkopts = append(info.clinkopts, &cgoTagsAndOpts{tags, joinedStr})
		case "pkg-config":
			return fmt.Errorf("%s: pkg-config not supported: %s", info.path, orig)
		default:
			return fmt.Errorf("%s: invalid #cgo verb: %s", info.path, orig)
		}
	}
	return nil
}

// splitQuoted splits the string s around each instance of one or more consecutive
// white space characters while taking into account quotes and escaping, and
// returns an array of substrings of s or an empty list if s contains only white space.
// Single quotes and double quotes are recognized to prevent splitting within the
// quoted region, and are removed from the resulting substrings. If a quote in s
// isn't closed err will be set and r will have the unclosed argument as the
// last element. The backslash is used for escaping.
//
// For example, the following string:
//
//	a b:"c d" 'e''f'  "g\""
//
// Would be parsed as:
//
//	[]string{"a", "b:c d", "ef", `g"`}
//
// Copied from go/build.splitQuoted
func splitQuoted(s string) (r []string, err error) {
	var args []string
	arg := make([]rune, len(s))
	escaped := false
	quoted := false
	quote := '\x00'
	i := 0
	for _, rune := range s {
		switch {
		case escaped:
			escaped = false
		case rune == '\\':
			escaped = true
			continue
		case quote != '\x00':
			if rune == quote {
				quote = '\x00'
				continue
			}
		case rune == '"' || rune == '\'':
			quoted = true
			quote = rune
			continue
		case unicode.IsSpace(rune):
			if quoted || i > 0 {
				quoted = false
				args = append(args, string(arg[:i]))
				i = 0
			}
			continue
		}
		arg[i] = rune
		i++
	}
	if quoted || i > 0 {
		args = append(args, string(arg[:i]))
	}
	if quote != 0 {
		err = errors.New("unclosed quote")
	} else if escaped {
		err = errors.New("unfinished escaping")
	}
	return args, err
}

// expandSrcDir expands any occurrence of ${SRCDIR}, making sure
// the result is safe for the shell.
//
// Copied from go/build.expandSrcDir
func expandSrcDir(str string, srcdir string) (string, bool) {
	// "\" delimited paths cause safeCgoName to fail
	// so convert native paths with a different delimiter
	// to "/" before starting (eg: on windows).
	srcdir = filepath.ToSlash(srcdir)
	if srcdir == "" {
		srcdir = "."
	}

	// Spaces are tolerated in ${SRCDIR}, but not anywhere else.
	chunks := strings.Split(str, "${SRCDIR}")
	if len(chunks) < 2 {
		return str, safeCgoName(str, false)
	}
	ok := true
	for _, chunk := range chunks {
		ok = ok && (chunk == "" || safeCgoName(chunk, false))
	}
	ok = ok && (srcdir == "" || safeCgoName(srcdir, true))
	res := strings.Join(chunks, srcdir)
	return res, ok && res != ""
}

// NOTE: $ is not safe for the shell, but it is allowed here because of linker options like -Wl,$ORIGIN.
// We never pass these arguments to a shell (just to programs we construct argv for), so this should be okay.
// See golang.org/issue/6038.
// The @ is for OS X. See golang.org/issue/13720.
// The % is for Jenkins. See golang.org/issue/16959.
// The ~ is for Bzlmod as it is used as a separator in repository names. It is special in shells (which we don't pass
// it to) and on Windows (where it can still be part of legitimate short paths).
const (
	safeString = "+-.,/0123456789=ABCDEFGHIJKLMNOPQRSTUVWXYZ_abcdefghijklmnopqrstuvwxyz:$@%~"
	safeSpaces = " "
)

var safeBytes = []byte(safeSpaces + safeString)

// Copied from go/build.safeCgoName
func safeCgoName(s string, spaces bool) bool {
	if s == "" {
		return false
	}
	safe := safeBytes
	if !spaces {
		safe = safe[len(safeSpaces):]
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < utf8.RuneSelf && bytes.IndexByte(safe, c) < 0 {
			return false
		}
	}
	return true
}

func isOSArchSpecific(info fileInfo, cgoTags *cgoTagsAndOpts) (osSpecific, archSpecific bool) {
	if info.goos != "" {
		osSpecific = true
	}
	if info.goarch != "" {
		archSpecific = true
	}

	checkTags := func(tags []string) {
		for _, tag := range tags {
			if IsKnownOS(tag) || tag == "unix" {
				osSpecific = true
			} else if IsKnownArch(tag) {
				archSpecific = true
			}
		}
	}
	checkTags(info.tags.tags())
	if osSpecific && archSpecific {
		return
	}

	checkTags(cgoTags.tags())
	return
}

// matchesOS checks if a value is equal to either an OS value or to any of its
// aliases.
func matchesOS(os, value string) bool {
	if os == value {
		return true
	}
	if value == "unix" {
		return rule.UnixOS[os]
	}
	for _, alias := range rule.OSAliases[os] {
		if alias == value {
			return true
		}
	}
	return false
}

// checkConstraints determines whether build constraints are satisfied on
// a given platform.
//
// The first few arguments describe the platform. genericTags is the set
// of build tags that are true on all platformConstraints. os and arch are the platform
// GOOS and GOARCH strings. If os or arch is empty, checkConstraints will
// return false in the presence of OS and architecture constraints, even
// if they are negated.
//
// The remaining arguments describe the file being tested. All of these may
// be empty or nil. osSuffix and archSuffix are filename suffixes. tags
// is the parsed build tags found near the top of the file. cgoTags
// is an extra set of tags in a #cgo directive.
func checkConstraints(c *config.Config, os, arch, osSuffix, archSuffix string, tags *buildTags, cgoTags *cgoTagsAndOpts) bool {
	if osSuffix != "" && !matchesOS(os, osSuffix) || archSuffix != "" && archSuffix != arch {
		return false
	}

	goConf := getGoConfig(c)

	if tags != nil {
		// Treat provided generic tags as "ignored tags", meaning that both
		// `tag` and `!tag` are considered true when evaluating build constraints
		isIgnoredTag := func(tag string) bool {
			return goConf.genericTags[tag]
		}

		tags = newBuildTags(dropNegationForIgnoredTags(tags.expr, isIgnoredTag))
	}

	checker := func(tag string) bool {
		if isDefaultIgnoredTag(tag) {
			return true
		}
		if IsKnownOS(tag) || tag == "unix" {
			if os == "" {
				return false
			}
			return matchesOS(os, tag)
		}

		if IsKnownArch(tag) {
			if arch == "" {
				return false
			}
			return arch == tag

		}

		return goConf.genericTags[tag]
	}

	return tags.eval(checker) && cgoTags.eval(checker)
}

// rulesGoSupportsOS returns whether the os tag is recognized by the version of
// rules_go being used. This avoids incompatibility between new versions of
// Gazelle and old versions of rules_go.
func rulesGoSupportsOS(v version.Version, os string) bool {
	if len(v) == 0 {
		return true
	}
	if v.Compare(version.Version{0, 23, 0}) < 0 &&
		(os == "aix" || os == "illumos") {
		return false
	}
	return true
}

// rulesGoSupportsArch returns whether the arch tag is recognized by the version
// of rules_go being used. This avoids incompatibility between new versions of
// Gazelle and old versions of rules_go.
func rulesGoSupportsArch(v version.Version, arch string) bool {
	if len(v) == 0 {
		return true
	}
	if v.Compare(version.Version{0, 23, 0}) < 0 &&
		arch == "riscv64" {
		return false
	}
	return true
}

// rulesGoSupportsPlatform returns whether the os and arch tag combination is
// recognized by the version of rules_go being used. This avoids incompatibility
// between new versions of Gazelle and old versions of rules_go.
func rulesGoSupportsPlatform(v version.Version, p rule.Platform) bool {
	if len(v) == 0 {
		return true
	}
	if v.Compare(version.Version{0, 23, 0}) < 0 &&
		(p.OS == "aix" && p.Arch == "ppc64" ||
			p.OS == "freebsd" && p.Arch == "arm64" ||
			p.OS == "illumos" && p.Arch == "amd64" ||
			p.OS == "linux" && p.Arch == "riscv64" ||
			p.OS == "netbsd" && p.Arch == "arm64" ||
			p.OS == "openbsd" && p.Arch == "arm64" ||
			p.OS == "windows" && p.Arch == "arm" ||
			p.OS == "windows" && p.Arch == "arm64") {
		return false
	}
	return true
}

// parseGoEmbed parses the text following "//go:embed" to extract the glob patterns.
// It accepts unquoted space-separated patterns as well as double-quoted and back-quoted Go strings.
// This is based on a similar function in cmd/compile/internal/gc/noder.go;
// this version calculates position information as well.
//
// Copied from go/build.parseGoEmbed.
func parseGoEmbed(args string, pos token.Position) ([]fileEmbed, error) {
	trimBytes := func(n int) {
		pos.Offset += n
		pos.Column += utf8.RuneCountInString(args[:n])
		args = args[n:]
	}
	trimSpace := func() {
		trim := strings.TrimLeftFunc(args, unicode.IsSpace)
		trimBytes(len(args) - len(trim))
	}

	var list []fileEmbed
	for trimSpace(); args != ""; trimSpace() {
		var path string
		pathPos := pos
	Switch:
		switch args[0] {
		default:
			i := len(args)
			for j, c := range args {
				if unicode.IsSpace(c) {
					i = j
					break
				}
			}
			path = args[:i]
			trimBytes(i)

		case '`':
			i := strings.Index(args[1:], "`")
			if i < 0 {
				return nil, fmt.Errorf("invalid quoted string in //go:embed: %s", args)
			}
			path = args[1 : 1+i]
			trimBytes(1 + i + 1)

		case '"':
			i := 1
			for ; i < len(args); i++ {
				if args[i] == '\\' {
					i++
					continue
				}
				if args[i] == '"' {
					q, err := strconv.Unquote(args[:i+1])
					if err != nil {
						return nil, fmt.Errorf("invalid quoted string in //go:embed: %s", args[:i+1])
					}
					path = q
					trimBytes(i + 1)
					break Switch
				}
			}
			if i >= len(args) {
				return nil, fmt.Errorf("invalid quoted string in //go:embed: %s", args)
			}
		}

		if args != "" {
			r, _ := utf8.DecodeRuneInString(args)
			if !unicode.IsSpace(r) {
				return nil, fmt.Errorf("invalid quoted string in //go:embed: %s", args)
			}
		}
		list = append(list, fileEmbed{path, pathPos})
	}
	return list, nil
}
