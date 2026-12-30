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

package walk

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	gzflag "github.com/bazel-contrib/bazel-gazelle/v2/flag"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	bzl "github.com/bazel-contrib/buildtools/v10/build"
	"github.com/bmatcuk/doublestar/v4"
)

// generationModeType represents one of the generation modes.
type generationModeType string

// Generation modes
const (
	// Update: update and maintain existing BUILD files
	generationModeUpdate generationModeType = "update_only"

	// Create: create new and update existing BUILD files
	generationModeCreate generationModeType = "create_and_update"
)

// TODO(#472): store location information to validate each exclude. They
// may be set in one directory and used in another. Excludes work on
// declared generated files, so we can't just stat.

type walkConfig struct {
	updateOnly   bool
	ignoreFilter *ignoreFilter
	// Exclusion patterns without glob syntax are kept in literalExcludes so
	// that they can be matched with a single lookup, all others are kept in
	// globExcludes. literalExcludes may be shared with other configs and
	// must be copied before it is modified.
	literalExcludes     map[string]struct{}
	globExcludes        []string
	excludeMatcher      *globMatcher
	followMatcher       *globMatcher
	ignore              bool
	follow              []string
	validBuildFileNames []string // to be copied to config.Config
}

const (
	walkName       = "_walk"
	walkNameCached = "_walkCached"
)

func getWalkConfig(c *config.Config) *walkConfig {
	return c.Exts[walkName].(*walkConfig)
}

func (wc *walkConfig) clone() *walkConfig {
	wcCopy := *wc
	// Clip globExcludes and follow. We may append to these slices in
	// multiple goroutines. Doing so should allocate a copy of the backing
	// array. Other slices are either immutable or replaced when written.
	// literalExcludes is copied by addExcludes before it is modified.
	wcCopy.globExcludes = slices.Clip(wcCopy.globExcludes)
	wcCopy.follow = slices.Clip(wcCopy.follow)
	return &wcCopy
}

func (wc *walkConfig) isExcludedDir(p string) bool {
	return path.Base(p) == ".git" || wc.ignoreFilter.isDirectoryIgnored(p) || wc.isExcludedByPattern(p)
}

func (wc *walkConfig) isExcludedFile(p string) bool {
	return wc.ignoreFilter.isFileIgnored(p) || wc.isExcludedByPattern(p)
}

// isExcludedByPattern reports whether p matches any exclude pattern, using
// a map lookup for literal patterns and the doublestar matcher for glob
// patterns.
func (wc *walkConfig) isExcludedByPattern(p string) bool {
	if _, ok := wc.literalExcludes[p]; ok {
		return true
	}
	return wc.excludeMatcher.match(p)
}

func (wc *walkConfig) shouldFollow(p string) bool {
	return wc.followMatcher.match(p)
}

var _ config.Configurer = (*Configurer)(nil)

type Configurer struct {
	// Excludes and BUILD filenames specified on the command line.
	// May be extending with BUILD directives.
	cliExcludes       []string
	cliBuildFileNames string

	// Alternate BUILD read/write directories
	readBuildFilesDir, writeBuildFilesDir string
}

func (cr *Configurer) RegisterFlags(fs *flag.FlagSet, cmd string, c *config.Config) {
	fs.Var(&gzflag.MultiFlag{Values: &cr.cliExcludes}, "exclude", "pattern that should be ignored (may be repeated)")
	fs.StringVar(&cr.cliBuildFileNames, "build_file_name", strings.Join(config.DefaultValidBuildFileNames, ","), "comma-separated list of valid build file names.\nThe first element of the list is the name of output build files to generate.")
	fs.StringVar(&cr.readBuildFilesDir, "experimental_read_build_files_dir", "", "path to a directory where build files should be read from (instead of -repo_root)")
	fs.StringVar(&cr.writeBuildFilesDir, "experimental_write_build_files_dir", "", "path to a directory where build files should be written to (instead of -repo_root)")
}

func (cr *Configurer) CheckFlags(_ *flag.FlagSet, c *config.Config) error {
	c.ValidBuildFileNames = strings.Split(cr.cliBuildFileNames, ",")
	if cr.readBuildFilesDir != "" {
		if filepath.IsAbs(cr.readBuildFilesDir) {
			c.ReadBuildFilesDir = cr.readBuildFilesDir
		} else {
			c.ReadBuildFilesDir = filepath.Join(c.WorkDir, cr.readBuildFilesDir)
		}
	}
	if cr.writeBuildFilesDir != "" {
		if filepath.IsAbs(cr.writeBuildFilesDir) {
			c.WriteBuildFilesDir = cr.writeBuildFilesDir
		} else {
			c.WriteBuildFilesDir = filepath.Join(c.WorkDir, cr.writeBuildFilesDir)
		}
	}

	ignoreFilter := newIgnoreFilter(c.RepoRoot)

	wc := &walkConfig{
		ignoreFilter:        ignoreFilter,
		validBuildFileNames: c.ValidBuildFileNames,
	}
	wc.addExcludes(cr.cliExcludes)
	c.Exts[walkName] = wc
	return nil
}

func (*Configurer) KnownDirectives() []string {
	return []string{"build_file_name", "directive_file", "generation_mode", "exclude", "follow", "ignore"}
}

func (cr *Configurer) Configure(_ context.Context, args config.ConfigureArgs) error {
	c := args.Config
	if c.Exts[walkNameCached] != nil {
		// A normal Configurer implementation would process directives and set
		// c.Exts[walkName] here. However, we've parallelized the tree walk and
		// processed the configuration ahead of time in configureForWalk. So instead,
		// the caller of this method (configure) sets c.Exts[walkNameCache] to the
		// preprocessed configuration. We copy it to c.Exts[walkName] instead of
		// re-processing directives.
		c.Exts[walkName] = c.Exts[walkNameCached]
		delete(c.Exts, walkNameCached)
	} else {
		// In some unit tests, c.Exts[walkNameCached] is not set.
		// Process directives normally using the same code.
		c.Exts[walkName] = configureForWalk(getWalkConfig(c), args.Rel, args.File)
	}
	c.ValidBuildFileNames = getWalkConfig(c).validBuildFileNames
	return nil
}

func configureForWalk(parent *walkConfig, rel string, f *rule.File) *walkConfig {
	wc := parent.clone()
	wc.ignore = false
	var excludes []string
	followsAdded := false

	if f != nil {
		for _, d := range f.Directives {
			switch d.Key {
			case "build_file_name":
				wc.validBuildFileNames = strings.Split(d.Value, ",")
			case "generation_mode":
				switch generationModeType(strings.TrimSpace(d.Value)) {
				case generationModeUpdate:
					wc.updateOnly = true
				case generationModeCreate:
					wc.updateOnly = false
				default:
					log.Fatalf("unknown generation_mode %q in //%s", d.Value, f.Pkg)
					continue
				}
			case "exclude":
				pattern := path.Join(rel, d.Value)
				if err := checkPathMatchPattern(pattern); err != nil {
					log.Printf("the exclusion pattern is not valid %q: %s", pattern, err)
					continue
				}
				excludes = append(excludes, pattern)
			case "follow":
				if err := checkPathMatchPattern(path.Join(rel, d.Value)); err != nil {
					log.Printf("the follow pattern is not valid %q: %s", path.Join(rel, d.Value), err)
					continue
				}
				wc.follow = append(wc.follow, path.Join(rel, d.Value))
				followsAdded = true
			case "ignore":
				if d.Value != "" {
					log.Printf("the ignore directive does not take any arguments. Did you mean to use gazelle:exclude instead? in //%s '# gazelle:ignore %s'", f.Pkg, d.Value)
				}
				wc.ignore = true
			}
		}
	}

	if followsAdded {
		wc.followMatcher = newGlobMatcher(wc.follow)
	}
	wc.addExcludes(excludes)

	return wc
}

type ignoreFilter struct {
	ignoreDirectoryGlobs []string
	ignorePaths          map[string]struct{}
}

func newIgnoreFilter(repoRoot string) *ignoreFilter {
	bazelignorePaths, err := loadBazelIgnore(repoRoot)
	if err != nil {
		log.Printf("error loading .bazelignore: %v", err)
	}

	repoDirectoryIgnores, err := loadRepoDirectoryIgnore(repoRoot)
	if err != nil {
		log.Printf("error loading REPO.bazel ignore_directories(): %v", err)
	}

	return &ignoreFilter{
		ignorePaths:          bazelignorePaths,
		ignoreDirectoryGlobs: repoDirectoryIgnores,
	}
}

func (f *ignoreFilter) isDirectoryIgnored(p string) bool {
	if _, ok := f.ignorePaths[p]; ok {
		return true
	}
	return matchAnyGlob(f.ignoreDirectoryGlobs, p)
}

func (f *ignoreFilter) isFileIgnored(p string) bool {
	_, ok := f.ignorePaths[p]
	return ok
}

func loadBazelIgnore(repoRoot string) (map[string]struct{}, error) {
	ignorePath := path.Join(repoRoot, ".bazelignore")
	file, err := os.Open(ignorePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf(".bazelignore exists but couldn't be read: %v", err)
	}
	defer file.Close()

	excludes := make(map[string]struct{})

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		ignore := strings.TrimSpace(scanner.Text())
		if ignore == "" || string(ignore[0]) == "#" {
			continue
		}
		// Bazel ignore paths are always relative to repo root.
		// Glob patterns are not supported.
		if strings.ContainsAny(ignore, "*?[") {
			log.Printf("the .bazelignore exclusion pattern must not be a glob %s", ignore)
			continue
		}

		// Clean the path to remove any extra '.', './' etc otherwise
		// the exclude matching won't work correctly.
		ignore = path.Clean(ignore)

		excludes[ignore] = struct{}{}
	}

	return excludes, scanner.Err()
}

func loadRepoDirectoryIgnore(repoRoot string) ([]string, error) {
	repoFilePath := path.Join(repoRoot, "REPO.bazel")
	repoFileContent, err := os.ReadFile(repoFilePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("REPO.bazel exists but couldn't be read: %v", err)
	}

	ast, err := bzl.Parse(repoRoot, repoFileContent)
	if err != nil {
		return nil, fmt.Errorf("failed to parse REPO.bazel: %v", err)
	}

	var ignoreDirectories []string

	// Search for ignore_directories([...ignore strings...])
	for _, expr := range ast.Stmt {
		if call, isCall := expr.(*bzl.CallExpr); isCall {
			if inv, isIdentCall := call.X.(*bzl.Ident); isIdentCall && inv.Name == "ignore_directories" {
				if len(call.List) != 1 {
					return nil, fmt.Errorf("REPO.bazel ignore_directories() expects one argument")
				}

				list, isList := call.List[0].(*bzl.ListExpr)
				if !isList {
					return nil, fmt.Errorf("REPO.bazel ignore_directories() unexpected argument type: %T", call.List[0])
				}

				for _, item := range list.List {
					if strExpr, isStr := item.(*bzl.StringExpr); isStr {
						if err := checkPathMatchPattern(strExpr.Value); err != nil {
							log.Printf("the ignore_directories() pattern %q is not valid: %s", strExpr.Value, err)
							continue
						}

						ignoreDirectories = append(ignoreDirectories, strExpr.Value)
					}
				}

				// Only a single ignore_directories() is supported in REPO.bazel and searching can stop.
				break
			}
		}
	}

	return ignoreDirectories, nil
}

func checkPathMatchPattern(pattern string) error {
	_, err := doublestar.Match(pattern, "x")
	return err
}

// addExcludes adds exclusion patterns to wc. doublestar matches patterns
// without glob metacharacters or escapes by string equality, so these are
// stored in a set instead of being matched one by one.
func (wc *walkConfig) addExcludes(patterns []string) {
	before := len(wc.globExcludes)
	var literals map[string]struct{}
	for _, p := range patterns {
		if strings.ContainsAny(p, `*?[]{}\`) {
			wc.globExcludes = append(wc.globExcludes, p)
			continue
		}
		if literals == nil {
			// literalExcludes may be shared with other configs.
			literals = make(map[string]struct{}, len(wc.literalExcludes)+len(patterns))
			maps.Copy(literals, wc.literalExcludes)
			wc.literalExcludes = literals
		}
		literals[p] = struct{}{}
	}
	if len(wc.globExcludes) != before {
		wc.excludeMatcher = newGlobMatcher(wc.globExcludes)
	}
}

type fallbackGlob struct {
	pattern  string
	prefix   string
	contains string
	noSlash  bool
}

type globMatcher struct {
	patterns         []string
	exactPaths       map[string]struct{}
	exactBasenames   map[string]struct{}
	basenameSuffixes []string
	basenamePrefixes []string
	pathSegments     []string
	basenameGlobs    []string
	fallbackGlobs    []fallbackGlob
}

func newGlobMatcher(patterns []string) *globMatcher {
	if len(patterns) == 0 {
		return nil
	}
	m := &globMatcher{patterns: slices.Clone(patterns)}
	for _, x := range patterns {
		if !utf8.ValidString(x) {
			m.fallbackGlobs = append(m.fallbackGlobs, fallbackGlob{pattern: x})
			continue
		}
		if !strings.ContainsAny(x, "*?[{\\") {
			if m.exactPaths == nil {
				m.exactPaths = make(map[string]struct{})
			}
			m.exactPaths[x] = struct{}{}
			continue
		}
		if strings.HasPrefix(x, "**/") && strings.HasSuffix(x, "/**") && len(x) > 6 {
			seg := x[3 : len(x)-3]
			if !strings.ContainsAny(seg, "/*?[{\\") {
				m.pathSegments = append(m.pathSegments, seg)
				continue
			}
		}
		if strings.HasPrefix(x, "**/") && x[3:] != "" && !strings.ContainsAny(x[3:], "/[{\\") {
			basePat := x[3:]
			switch {
			case !strings.ContainsAny(basePat, "*?"):
				if m.exactBasenames == nil {
					m.exactBasenames = make(map[string]struct{})
				}
				m.exactBasenames[basePat] = struct{}{}
			case strings.HasPrefix(basePat, "*") && len(basePat) > 1 && !strings.ContainsAny(basePat[1:], "*?"):
				m.basenameSuffixes = append(m.basenameSuffixes, basePat[1:])
			case strings.HasSuffix(basePat, "*") && len(basePat) > 1 && !strings.ContainsAny(basePat[:len(basePat)-1], "*?"):
				m.basenamePrefixes = append(m.basenamePrefixes, basePat[:len(basePat)-1])
			default:
				m.basenameGlobs = append(m.basenameGlobs, basePat)
			}
			continue
		}
		fg := fallbackGlob{pattern: x}
		if idx := strings.IndexAny(x, "*?[{\\"); idx > 0 {
			pre := x[:idx]
			// doublestar "dir/**" also matches "dir" itself, so strip the slash before "**".
			if strings.HasSuffix(pre, "/") && strings.HasPrefix(x[idx:], "**") {
				pre = pre[:len(pre)-1]
			}
			fg.prefix = pre
		}
		if !strings.ContainsAny(x, "/{[\\") && !strings.Contains(x, "**") {
			fg.noSlash = true
		} else if strings.HasPrefix(x, "**/") && strings.HasSuffix(x, "/*") && len(x) > 5 {
			mid := x[3 : len(x)-2]
			if !strings.ContainsAny(mid, "*?[{\\") {
				fg.contains = mid + "/"
			}
		}
		m.fallbackGlobs = append(m.fallbackGlobs, fg)
	}
	return m
}

func (m *globMatcher) match(p string) bool {
	if m == nil {
		return false
	}
	if !utf8.ValidString(p) {
		return matchAnyGlob(m.patterns, p)
	}
	if len(m.exactPaths) > 0 {
		if _, ok := m.exactPaths[p]; ok {
			return true
		}
	}
	base := p
	if slash := strings.LastIndexByte(p, '/'); slash >= 0 {
		base = p[slash+1:]
	}
	if len(m.exactBasenames) > 0 {
		if _, ok := m.exactBasenames[base]; ok {
			return true
		}
	}
	for _, s := range m.basenameSuffixes {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	for _, pre := range m.basenamePrefixes {
		if strings.HasPrefix(base, pre) {
			return true
		}
	}
	for _, seg := range m.pathSegments {
		if hasPathSegment(p, seg) {
			return true
		}
	}
	if p != "" {
		for _, pat := range m.basenameGlobs {
			if doublestar.MatchUnvalidated(pat, base) {
				return true
			}
		}
	}
	hasSlash := strings.IndexByte(p, '/') >= 0
	for _, fg := range m.fallbackGlobs {
		if fg.noSlash && hasSlash {
			continue
		}
		if fg.prefix != "" && !strings.HasPrefix(p, fg.prefix) {
			continue
		}
		if fg.contains != "" && !strings.Contains(p, fg.contains) {
			continue
		}
		if doublestar.MatchUnvalidated(fg.pattern, p) {
			return true
		}
	}
	return false
}

func hasPathSegment(p, seg string) bool {
	for offset := 0; ; {
		idx := strings.Index(p[offset:], seg)
		if idx < 0 {
			return false
		}
		i := offset + idx
		if (i == 0 || p[i-1] == '/') && (i+len(seg) == len(p) || p[i+len(seg)] == '/') {
			return true
		}
		offset = i + 1
	}
}

func matchAnyGlob(patterns []string, path string) bool {
	if len(patterns) == 0 {
		return false
	}
	baseStart := strings.LastIndexByte(path, '/') + 1
	for _, x := range patterns {
		candidate := path
		// Match simple **/basename patterns without backtracking over ancestors.
		// Classes, alternatives and escapes retain the full matcher semantics.
		if baseStart > 0 && strings.HasPrefix(x, "**/") && x[3:] != "" && !strings.ContainsAny(x[3:], "/[{\\") {
			x = x[3:]
			candidate = path[baseStart:]
		}
		if doublestar.MatchUnvalidated(x, candidate) {
			return true
		}
	}
	return false
}
