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

package proto

import (
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// FileInfo contains metadata extracted from a .proto file.
type FileInfo struct {
	Path, Name string

	PackageName string

	Options []Option
	Imports []string

	HasServices bool

	Services []string
	Messages []string
	Enums []string
}

// Option represents a top-level option statement in a .proto file. Only
// string options are supported for now.
type Option struct {
	Key, Value string
}

var protoRe = buildProtoRegexp()

func ProtoFileInfo(dir, name string) FileInfo {
	info := FileInfo{
		Path: filepath.Join(dir, name),
		Name: name,
	}
	content, err := os.ReadFile(info.Path)
	if err != nil {
		log.Printf("%s: error reading proto file: %v", info.Path, err)
		return info
	}

	depth := 0          // number of open braces
	aggregateDepth := 0 // the same inside of an option value like "= { ... }"
	for match, rest := nextProtoMatch(content); match != nil; match, rest = nextProtoMatch(rest) {
		if aggregateDepth > 0 {
			// The names in here are fields and values, so words like "message"
			// don't declare anything. Only look for the end.
			if text := match[0]; !strings.ContainsRune(`/"'`, rune(text[0])) { // not a comment or string
				switch text[len(text)-1] {
				case '{':
					aggregateDepth++
				case '}':
					aggregateDepth--
				}
			}
			continue
		}

		switch {
		case match[valueSubexpIndex] != nil:
			aggregateDepth = 1

		case match[importSubexpIndex] != nil:
			imp := unquoteProtoString(match[importSubexpIndex])
			info.Imports = append(info.Imports, imp)

		case match[packageSubexpIndex] != nil:
			pkg := string(match[packageSubexpIndex])
			if info.PackageName == "" {
				info.PackageName = pkg
			}

		case match[optkeySubexpIndex] != nil:
			key := string(match[optkeySubexpIndex])
			value := unquoteProtoString(match[optvalSubexpIndex])
			info.Options = append(info.Options, Option{key, value})

		case match[serviceSubexpIndex] != nil:
			depth++
			if depth > 1 {
				// Services are only declared at file scope.
				continue
			}
			info.HasServices = true

			// match is of the format "service ServiceName {".
			// extract just the service name
			fullMatch := string(match[serviceSubexpIndex])
			if serviceName, ok := extractObjectName(fullMatch); ok {
				info.Services = append(info.Services, serviceName)
			}

		case match[messageSubexpIndex] != nil:
			depth++
			// match is of the format "message MessageName {".
			// extract just the message name
			fullMatch := string(match[messageSubexpIndex])
			if messageName, ok := extractObjectName(fullMatch); ok {
				info.Messages = append(info.Messages, messageName)
			}



		case match[enumSubexpIndex] != nil:
			depth++
			// match is of the format "enum EnumName {".
			// extract just the enum name
			fullMatch := string(match[enumSubexpIndex])
			if enumName, ok := extractObjectName(fullMatch); ok {
				info.Enums = append(info.Enums, enumName)
			}


		case match[braceSubexpIndex] != nil:
			if match[braceSubexpIndex][0] == '{' {
				depth++
			} else if depth > 0 {
				depth--
			}

		default:
			// Comment or other string literal matched. Nothing to extract.
		}
	}
	sort.Strings(info.Imports)

	return info
}

// nextProtoMatch returns the first match of protoRe in content with its
// submatches, and the content after it. The match is nil if there is none.
// A generated file can have a lot of matches, so they aren't collected.
func nextProtoMatch(content []byte) (match [][]byte, rest []byte) {
	loc := protoRe.FindSubmatchIndex(content)
	if loc == nil {
		return nil, nil
	}
	match = make([][]byte, len(loc)/2)
	for i := range match {
		if start, end := loc[2*i], loc[2*i+1]; start >= 0 {
			match[i] = content[start:end]
		}
	}
	return match, content[loc[1]:]
}

const (
	importSubexpIndex  = 1
	packageSubexpIndex = 2
	optkeySubexpIndex  = 3
	optvalSubexpIndex  = 4
	serviceSubexpIndex = 5
	messageSubexpIndex = 6
	enumSubexpIndex = 7
	valueSubexpIndex   = 8
	braceSubexpIndex   = 9
)

// Based on https://developers.google.com/protocol-buffers/docs/reference/proto3-spec
func buildProtoRegexp() *regexp.Regexp {
	hexEscape := `\\[xX][0-9a-fA-F]{2}`
	octEscape := `\\[0-7]{3}`
	charEscape := `\\[abfnrtv'"\\]`
	charValue := strings.Join([]string{hexEscape, octEscape, charEscape, "[^\x00\n\\'\\\"\\\\]"}, "|")
	strLit := `'(?:` + charValue + `|")*'|"(?:` + charValue + `|')*"`
	ident := `[A-Za-z][A-Za-z0-9_]*`
	fullIdent := ident + `(?:\.` + ident + `)*`
	importStmt := `\bimport\s*(?:public|weak)?\s*(?P<import>` + strLit + `)\s*;`
	packageStmt := `\bpackage\s+(?P<package>` + fullIdent + `)\s*;`
	optionStmt := `\boption\s+(?P<optkey>` + fullIdent + `)\s*=\s*(?P<optval>` + strLit + `)\s*;`
	serviceStmt := `(?P<service>service\s+` + ident + `\s*{)`
	messageStmt := `(?P<message>message\s+` + ident + `\s*{)`
	enumStmt := `(?P<enum>enum\s+` + ident + `\s*{)`
	lineComment := `//[^\n]*`
	// A comment without an end goes up to the end of the file, and a string
	// literal without an end up to the end of the line. Without a match for them,
	// each "/*" or quote inside of them would be tried again.
	blockComment := `/\*(?s:.*?)(?:\*/|\z)`
	// Match the remaining string literals too, so that "/*" or "//" inside of
	// them, as in the HTTP path "/v1/{name=shelves/*}", doesn't start a comment.
	otherStrLit := `'(?:[^'\\\n]|\\.)*'?|"(?:[^"\\\n]|\\.)*"?`
	// The start of an option value like "= { ... }", maybe with comments before
	// the brace. Each comment has to end where it really ends, or a brace inside
	// of it would match. Unlike \s, [[:space:]] includes the vertical tab.
	aggregate := `(?P<value>=(?:[[:space:]]|//[^\n]*\n|/\*(?:[^*]|\*+[^*/])*\*+/)*{)`
	brace := `(?P<brace>[{}])`
	protoReSrc := strings.Join([]string{importStmt, packageStmt, optionStmt, serviceStmt, messageStmt, enumStmt, lineComment, blockComment, otherStrLit, aggregate, brace}, "|")
	return regexp.MustCompile(protoReSrc)
}

// unquoteProtoString decodes a string literal matched by strLit in
// buildProtoRegexp. All escapes in q are known to be valid and complete.
func unquoteProtoString(q []byte) string {
	q = q[1 : len(q)-1]
	s := make([]byte, 0, len(q))
	for i := 0; i < len(q); i++ {
		if q[i] != '\\' {
			s = append(s, q[i])
			continue
		}
		i++
		switch c := q[i]; c {
		case 'a':
			s = append(s, '\a')
		case 'b':
			s = append(s, '\b')
		case 'f':
			s = append(s, '\f')
		case 'n':
			s = append(s, '\n')
		case 'r':
			s = append(s, '\r')
		case 't':
			s = append(s, '\t')
		case 'v':
			s = append(s, '\v')
		case 'x', 'X':
			b, _ := strconv.ParseUint(string(q[i+1:i+3]), 16, 8)
			s = append(s, byte(b))
			i += 2
		case '0', '1', '2', '3', '4', '5', '6', '7':
			b, _ := strconv.ParseUint(string(q[i:i+3]), 8, 16)
			s = append(s, byte(b))
			i += 2
		default: // quote or backslash
			s = append(s, c)
		}
	}
	return string(s)
}

func extractObjectName(fullMatch string) (response string, ok bool) {
	fields := strings.Fields(fullMatch)
	if len(fields) < 2 {
	  // expect as least two fields. Input is malformed
	  return "", false
	}

	return strings.TrimSuffix(fields[1], "{"), true
  }
