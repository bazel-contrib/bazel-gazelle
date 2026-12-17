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

// Package update provides the driver logic for Gazelle, shared by v1 and v2.
//
// No compatibility guarantee is made for this package. It is an internal
// package but cannot be in an "internal" directory because it needs to be
// imported by both cmd/gazelle and v2/cmd/gazelle.
package update

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"iter"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/bazel-contrib/bazel-gazelle/v2/compat"
	"github.com/bazel-contrib/bazel-gazelle/v2/config"
	gzerrors "github.com/bazel-contrib/bazel-gazelle/v2/errors"
	gzflag "github.com/bazel-contrib/bazel-gazelle/v2/flag"
	"github.com/bazel-contrib/bazel-gazelle/v2/internal/wspace"
	"github.com/bazel-contrib/bazel-gazelle/v2/label"
	"github.com/bazel-contrib/bazel-gazelle/v2/language"
	"github.com/bazel-contrib/bazel-gazelle/v2/merger"
	"github.com/bazel-contrib/bazel-gazelle/v2/resolve"
	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
	"github.com/bazel-contrib/bazel-gazelle/v2/walk"
	"github.com/bazel-contrib/buildtools/v10/build"
	"github.com/bazelbuild/bazel-gazelle/repo"
	walkv1 "github.com/bazelbuild/bazel-gazelle/walk"
)

// updateConfig holds configuration information needed to run the fix and
// update commands. This includes everything in config.Config, but it also
// includes some additional fields that aren't relevant to other packages.
type updateConfig struct {
	dirs                   []string
	emit                   emitFunc
	repos                  []repo.Repo
	workspaceFiles         []*rule.File
	walkMode               walk.Mode
	patchPath              string
	patchBuffer            bytes.Buffer
	print0                 bool
	profile                Profiler
	removeNoopKeepComments bool
	printVersion           bool

	// Experimental build graph settings. See graph.go.
	buildGraph  bool
	graphJSON   string
	graphDOT    string
	graphCycles cycleMode
	// graphCyclesFlagSet is true if -graph_cycles was passed explicitly; it
	// then takes precedence over the "# gazelle:graph_cycles" directive.
	graphCyclesFlagSet bool
}

type emitFunc func(c *config.Config, f *rule.File) error

var modeFromName = map[string]emitFunc{
	"print": printFile,
	"fix":   fixFile,
	"diff":  diffFile,
}

const updateName = "_update"

func getUpdateConfig(c *config.Config) *updateConfig {
	return c.Exts[updateName].(*updateConfig)
}

var _ config.Configurer = (*updateConfigurer)(nil)

type updateConfigurer struct {
	knownLanguages []string
	mode           string
	recurse        recurseMode
	knownImports   []string
	repoConfigPath string
	cpuProfile     string
	memProfile     string
	graphCycles    string
}

type recurseMode int

const (
	// Visit directories recursively only if there are no positional arguments.
	recurseAuto recurseMode = iota
	recurseAlways
	recurseNever
)

type recurseFlag struct {
	mode *recurseMode
}

func (f recurseFlag) Set(s string) error {
	switch s {
	case "auto":
		*f.mode = recurseAuto
	case "true":
		*f.mode = recurseAlways
	case "false":
		*f.mode = recurseNever
	default:
		return fmt.Errorf("invalid value for -r=%s; valid values are 'auto', 'true', 'false'", s)
	}
	return nil
}

func (f recurseFlag) String() string {
	if f.mode == nil {
		return "auto"
	}
	switch *f.mode {
	case recurseAuto:
		return "auto"
	case recurseAlways:
		return "true"
	case recurseNever:
		return "false"
	default:
		return "unknown"
	}
}

func (f recurseFlag) IsBoolFlag() bool {
	return true
}

func (ucr *updateConfigurer) RegisterFlags(fs *flag.FlagSet, cmd string, c *config.Config) {
	uc := &updateConfig{}
	c.Exts[updateName] = uc

	c.ShouldFix = cmd == "fix"

	ucr.recurse = recurseAuto
	if MajorVersion <= 1 {
		ucr.recurse = recurseAlways
		// HACK: set -index=true by default in v1. Ideally, -index would be
		// registered here and not by config.Configurer so we could set its default
		// directly. But extensions may rely on config.Configurer in unit tests,
		// and they can't use updateConfigurer at all.
		if indexFlag := fs.Lookup("index"); indexFlag != nil {
			indexFlag.Value.Set("true")
		}
	}

	fs.StringVar(&ucr.mode, "mode", "fix", "print: prints all of the updated BUILD files\n\tfix: rewrites all of the BUILD files in place\n\tdiff: computes the rewrite but then just does a diff")
	if cmd == "fix" {
		c.ShouldFix = true
	} else if MajorVersion >= 2 {
		fs.BoolVar(&c.ShouldFix, "fix", false, "when true, clean up deprecated usages of rules with potentially destructive transformations")
	}
	fs.Var(recurseFlag{mode: &ucr.recurse}, "r", "when true, gazelle will update subdirectories recursively")
	fs.StringVar(&uc.patchPath, "patch", "", "when set with -mode=diff, gazelle will write to a file instead of stdout")
	fs.BoolVar(&uc.print0, "print0", false, "when set with -mode=fix, gazelle will print the names of rewritten files separated with \\0 (NULL)")
	fs.StringVar(&ucr.cpuProfile, "cpuprofile", "", "write cpu profile to `file`")
	fs.StringVar(&ucr.memProfile, "memprofile", "", "write memory profile to `file`")
	fs.Var(&gzflag.MultiFlag{Values: &ucr.knownImports}, "known_import", "import path for which external resolution is skipped (can specify multiple times)")
	fs.StringVar(&ucr.repoConfigPath, "repo_config", "", "file where Gazelle should load repository configuration. Defaults to WORKSPACE.")
	fs.BoolVar(&uc.removeNoopKeepComments, "remove_noop_keep_comments", false, "when set, gazelle will remove noop keep comments from BUILD files")
	fs.BoolVar(&uc.printVersion, "version", false, "print gazelle's version and a list of extensions, then exit")
	if MajorVersion >= 2 {
		fs.BoolVar(&uc.buildGraph, "experimental_build_graph", false, "EXPERIMENTAL: build a dependency graph, link imports through it, and report dependency cycles")
		fs.StringVar(&uc.graphJSON, "graph_json", "", "with -experimental_build_graph, write the build graph as JSON to `file`")
		fs.StringVar(&uc.graphDOT, "graph_dot", "", "with -experimental_build_graph, write the build graph in Graphviz DOT format to `file`")
		fs.StringVar(&ucr.graphCycles, "graph_cycles", string(cyclesWarning), "with -experimental_build_graph, how to report dependency cycles: error, warning, or off; overrides the root \"# gazelle:graph_cycles\" directive")
	}
}

func (ucr *updateConfigurer) CheckFlags(fs *flag.FlagSet, c *config.Config) error {
	uc := getUpdateConfig(c)

	if uc.printVersion {
		printVersion(ucr.knownLanguages)
		return errVersion
	}

	var ok bool
	uc.emit, ok = modeFromName[ucr.mode]
	if !ok {
		return fmt.Errorf("unrecognized emit mode: %q", ucr.mode)
	}

	if MajorVersion >= 2 {
		mode, err := parseCycleMode(ucr.graphCycles)
		if err != nil {
			return err
		}
		uc.graphCycles = mode
		fs.Visit(func(f *flag.Flag) { uc.graphCyclesFlagSet = uc.graphCyclesFlagSet || f.Name == "graph_cycles" })
	}
	if uc.patchPath != "" && ucr.mode != "diff" {
		return fmt.Errorf("-patch set but -mode is %s, not diff", ucr.mode)
	}
	if uc.patchPath != "" && !filepath.IsAbs(uc.patchPath) {
		uc.patchPath = filepath.Join(c.WorkDir, uc.patchPath)
	}
	p, err := NewProfiler(ucr.cpuProfile, ucr.memProfile)
	if err != nil {
		return err
	}
	uc.profile = p

	dirs := fs.Args()
	if len(dirs) == 0 {
		dirs = []string{"."}
	}
	uc.dirs = make([]string, len(dirs))
	for i, arg := range dirs {
		dir := arg
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(c.WorkDir, dir)
		}
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			return fmt.Errorf("%s: failed to resolve symlinks: %v", arg, err)
		}
		if !isDescendingDir(dir, c.RepoRoot) {
			return fmt.Errorf("%s: not a subdirectory of repo root %s", arg, c.RepoRoot)
		}
		uc.dirs[i] = dir
	}

	indexAll := c.IndexLibraries && !c.IndexLazy
	recurse := ucr.recurse == recurseAlways || (ucr.recurse == recurseAuto && len(fs.Args()) == 0)
	switch {
	case recurse && indexAll:
		uc.walkMode = walk.VisitAllUpdateSubdirsMode
	case !recurse && indexAll:
		uc.walkMode = walk.VisitAllUpdateDirsMode
	case recurse && !indexAll:
		uc.walkMode = walk.UpdateSubdirsMode
	case !recurse && !indexAll:
		uc.walkMode = walk.UpdateDirsMode
	}

	// Load the repo configuration file (WORKSPACE by default) to find out
	// names and prefixes of other go_repositories. This affects external
	// dependency resolution for Go.
	// TODO(jayconrod): Go-specific code should be moved to language/go.
	if ucr.repoConfigPath == "" {
		ucr.repoConfigPath = wspace.FindWORKSPACEFile(c.RepoRoot)
	}
	repoConfigFile, err := rule.LoadWorkspaceFile(ucr.repoConfigPath, "")
	if err != nil && !os.IsNotExist(err) && !isDirErr(err) {
		return err
	} else if err == nil {
		c.Repos, _, err = repo.ListRepositories(repoConfigFile)
		if err != nil {
			return err
		}
	}
	for _, imp := range ucr.knownImports {
		uc.repos = append(uc.repos, repo.Repo{
			Name:     label.ImportPathToBazelRepoName(imp),
			GoPrefix: imp,
		})
	}

	for _, r := range c.Repos {
		if r.Kind() == "go_repository" {
			var name string
			if apparentName := c.ModuleToApparentName(r.AttrString("module_name")); apparentName != "" {
				name = apparentName
			} else {
				name = r.Name()
			}
			uc.repos = append(uc.repos, repo.Repo{
				Name:      name,
				GoPrefix:  r.AttrString("importpath"),
				PrefixDir: r.AttrString("prefix_dir"),
			})
		}
	}

	// If the repo configuration file is not WORKSPACE, also load WORKSPACE
	// and any declared macro files so we can apply fixes.
	workspacePath := wspace.FindWORKSPACEFile(c.RepoRoot)
	var workspace *rule.File
	if ucr.repoConfigPath == workspacePath {
		workspace = repoConfigFile
	} else {
		workspace, err = rule.LoadWorkspaceFile(workspacePath, "")
		if err != nil && !os.IsNotExist(err) && !isDirErr(err) {
			return err
		}
	}
	if workspace != nil {
		_, repoFileMap, err := repo.ListRepositories(workspace)
		if err != nil {
			return err
		}
		seen := make(map[*rule.File]bool)
		for _, f := range repoFileMap {
			if !seen[f] {
				uc.workspaceFiles = append(uc.workspaceFiles, f)
				seen[f] = true
			}
		}
		sort.Slice(uc.workspaceFiles, func(i, j int) bool {
			return uc.workspaceFiles[i].Path < uc.workspaceFiles[j].Path
		})
	}

	return nil
}

func (ucr *updateConfigurer) KnownDirectives() []string {
	if MajorVersion >= 2 {
		return []string{"graph_cycles"}
	}
	return nil
}

// Configure applies "# gazelle:graph_cycles", which is only valid in the root
// build file. An explicit -graph_cycles flag takes precedence.
func (ucr *updateConfigurer) Configure(ctx context.Context, args config.ConfigureArgs) error {
	if MajorVersion < 2 || args.File == nil {
		return nil
	}
	for _, d := range args.File.Directives {
		if d.Key != "graph_cycles" {
			continue
		}
		if args.Rel != "" {
			return fmt.Errorf("%s: gazelle:graph_cycles may only be set in the root build file", args.File.Path)
		}
		mode, err := parseCycleMode(d.Value)
		if err != nil {
			return fmt.Errorf("%s: %w", args.File.Path, err)
		}
		if uc := getUpdateConfig(args.Config); !uc.graphCyclesFlagSet {
			uc.graphCycles = mode
		}
	}
	return nil
}

// visitRecord stores information about a directory visited with
// packages.Walk.
type visitRecord struct {
	// pkgRel is the slash-separated path to the visited directory, relative to
	// the repository root. "" for the repository root itself.
	pkgRel string

	// c is the configuration for the directory with directives applied.
	c *config.Config

	// rules is a list of generated rules.
	rules []*rule.Rule

	// empty is a list of empty rules that may be deleted.
	empty []*rule.Rule

	// file is the build file being processed.
	file *rule.File

	// mappedKinds are mapped kinds used during this visit.
	mappedKinds    []config.MappedKind
	mappedKindInfo map[string]rule.KindInfo

	// aliasedKinds maps wrapper macro names to the kind they wrap, with
	// map_kind replacements already applied. See resolveAliasMap.
	aliasedKinds map[string]string
}

var genericLoads = []rule.LoadInfo{
	{
		Name:    "@bazel_gazelle//:def.bzl",
		Symbols: []string{"gazelle"},
	},
}

// ExitError is returned when gazelle should exit non-zero without printing an
// error message. This avoids redundancy, since errors are generally logged
// as they happen.
var ExitError = errors.New("exit 1 due to errors")

func Run(
	ctx context.Context,
	languagesRaw []language.Language,
	wd string,
	args []string) error {

	langNames := make([]string, 0, len(languagesRaw))
	for _, lang := range languagesRaw {
		langNames = append(langNames, lang.Name())
	}
	sort.Strings(langNames)

	cexts := make([]config.Configurer, 0, len(languagesRaw)+4)
	cexts = append(cexts,
		&config.CommonConfigurer{},
		&updateConfigurer{knownLanguages: langNames},
		&walk.Configurer{},
		&resolve.Configurer{})
	flagExts := make([]compat.FlagConfigurer, 0, cap(cexts))
	for _, cext := range cexts {
		if flagExt, ok := cext.(compat.FlagConfigurer); ok {
			flagExts = append(flagExts, flagExt)
		}
	}

	languages := make([]compat.CompleteLanguage, 0, len(languagesRaw))
	finders := make([]resolve.Finder, 0, len(languagesRaw))
	for _, lang := range languagesRaw {
		languages = append(languages, compat.LanguageWithDefaults(lang))
		if c, ok := lang.(config.Configurer); ok {
			cexts = append(cexts, c)
		}
		if f, ok := lang.(compat.FlagConfigurer); ok {
			flagExts = append(flagExts, f)
		}
		if f, ok := lang.(resolve.Finder); ok {
			finders = append(finders, f)
		}
	}

	c, err := newFixUpdateConfiguration(wd, args, flagExts)
	if errors.Is(err, errVersion) {
		// sentinel error; we printed the version, and nothing went wrong.
		return nil
	} else if err != nil {
		return err
	}
	uc := getUpdateConfig(c)

	errHandler := &errorHandler{strict: c.Strict}

	mrslv := newMetaResolver()
	kinds := make(map[string]rule.KindInfo)
	type languageKind struct {
		lang, kind string
	}
	kindsByLanguage := make(map[languageKind]rule.KindInfo)
	for kind, info := range rule.GenericKinds {
		kinds[kind] = info
	}
	loads := genericLoads
	for _, lang := range languages {
		langName := lang.Name()
		for _, load := range lang.ApparentLoads(c.ModuleToApparentName) {
			load.Symbols = slices.Clone(load.Symbols)
			loads = append(loads, load)
		}
		for _, kind := range lang.Kinds() {
			mrslv.AddBuiltin(kind.Name, lang)
			kinds[kind.Name] = kind
			kindsByLanguage[languageKind{lang: langName, kind: kind.Name}] = kind
			loads = AddKindToLoadList(c, loads, kind)
		}
	}

	if err = fixRepoFiles(c, loads); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, lang := range languages {
		if err := lang.OnStart(ctx); err != nil {
			if !errHandler.handle(lang, err) {
				return errHandler.exitError()
			}
		}
	}

	// Visit all directories in the repository.
	var visits []visitRecord
	defer func() {
		if err := uc.profile.Stop(); err != nil {
			log.Printf("stopping profiler: %v", err)
		}
	}()

	rule.RemoveNoopKeepComments = uc.removeNoopKeepComments || c.ShouldFix

	cache := walk.NewCache(c)
	// Support v1 extensions that call walkv1.GetDirInfo directly instead of
	// cache.GetDirInfo. The old version relies on this global state.
	cleanup := walkv1.SetGlobalCache_InternalDoNotCall(cache)
	defer cleanup()
	var gr *graphRun
	indexerForRule := mrslv.Indexer
	if uc.buildGraph {
		gr, err = newGraphRun(ctx, c, languages, mrslv, cache)
		if err != nil && !errHandler.handle(nil, err) {
			return errHandler.exitError()
		}
		// Share Indexer results between RuleIndex and the graph.
		indexerForRule = gr.indexer
	}
	ruleIndex := resolve.NewRuleIndex(indexerForRule, finders, cache)
	walkErr := walk.Walk(ctx, c, cexts, cache, uc.dirs, uc.walkMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
		dir := args.Dir
		rel := args.Rel
		c := args.Config
		update := args.Update
		f := args.File
		subdirs := args.Subdirs
		regularFiles := args.RegularFiles
		genFiles := args.GenFiles

		// Register aliases with every configured mapping: an alias may wrap a
		// mapped kind even when this package generated no rule of that kind.
		mrslv.AliasedKinds(rel, c.AliasMap)
		for _, repl := range c.KindMap {
			mrslv.MappedKind(rel, repl)
		}

		// If this file is ignored or if Gazelle was not asked to update this
		// directory, just index the build file and move on.
		if !update {
			if gr != nil && c.IndexLibraries && f != nil {
				if err := gr.indexPackage(ctx, c, f, kinds); err != nil && !errHandler.handle(nil, err) {
					return walk.WalkFuncResult{}, errHandler.exitError()
				}
			}
			if c.IndexLibraries && f != nil {
				for _, r := range f.Rules {
					if err := ruleIndex.AddRule(ctx, c, r, f); err != nil {
						if !errHandler.handle(nil, err) {
							return walk.WalkFuncResult{}, errHandler.exitError()
						}
					}
				}
			}
			return walk.WalkFuncResult{}, nil
		}

		// Fix any problems in the file.
		if f != nil {
			for lang := range filterLanguages(c, languages) {
				if err := lang.Fix(ctx, language.FixArgs{
					Config: c,
					Rel:    rel,
					File:   f,
					Cache:  cache,
				}); err != nil {
					if !errHandler.handle(lang, err) {
						return walk.WalkFuncResult{}, errHandler.exitError()
					}
				}
			}
		}

		// Generate rules.
		var empty, gen []*rule.Rule
		var relsToVisit []string
		for lang := range filterLanguages(c, languages) {
			res, err := lang.Generate(ctx, language.GenerateArgs{
				Config:       c,
				Dir:          dir,
				Rel:          rel,
				File:         f,
				Subdirs:      subdirs,
				RegularFiles: regularFiles,
				GenFiles:     genFiles,
				OtherEmpty:   empty,
				OtherGen:     gen,
				Cache:        cache,
			})
			if err != nil {
				if !errHandler.handle(lang, err) {
					return walk.WalkFuncResult{}, errHandler.exitError()
				}
			}
			if len(res.Imports) > 0 {
				if len(res.Gen) != len(res.Imports) {
					errHandler.handle(lang, fmt.Errorf("%s: generated %d rules but returned %d imports", rel, len(res.Gen), len(res.Imports)))
					// Ignore res.Gen if res.Imports was set incorrectly.
					continue
				}
				for i := range res.Gen {
					res.Gen[i].SetPrivateAttr(importsPrivateAttr, res.Imports[i])
				}
			}
			langName := lang.Name()
			for _, rs := range [][]*rule.Rule{res.Empty, res.Gen} {
				for _, r := range rs {
					r.SetPrivateAttr(langPrivateAttr, lang)
					if kind, ok := kindsByLanguage[languageKind{lang: langName, kind: r.Kind()}]; ok {
						r.SetPrivateAttr(kindPrivateAttr, kind)
					}
				}
			}
			empty = append(empty, res.Empty...)
			gen = append(gen, res.Gen...)
			if c.IndexLibraries {
				relsToVisit = append(relsToVisit, res.RelsToIndex...)
			}
		}
		if f == nil && len(gen) == 0 {
			return walk.WalkFuncResult{RelsToVisit: relsToVisit}, nil
		}

		// Apply and record relevant kind mappings.
		var (
			mappedKinds    []config.MappedKind
			mappedKindInfo = make(map[string]rule.KindInfo)
		)
		// We apply map_kind to all rules, including pre-existing ones.
		var allRules []*rule.Rule
		allRules = append(allRules, gen...)
		if f != nil {
			allRules = append(allRules, f.Rules...)
		}

		maybeRecordReplacement := func(ruleKind string) (*string, error) {
			repl, lookupErr := lookupMapKindReplacement(c.KindMap, ruleKind)
			if lookupErr != nil {
				return nil, lookupErr
			}
			if repl != nil {
				mappedKindInfo[repl.KindName] = kinds[ruleKind]
				mappedKinds = append(mappedKinds, *repl)
				mrslv.MappedKind(rel, *repl)
				return &repl.KindName, nil
			}
			return nil, nil
		}

		var errs []error
		for _, r := range allRules {
			if replacementName, mapErr := maybeRecordReplacement(r.Kind()); mapErr != nil {
				errs = append(errs, fmt.Errorf("looking up mapped kind: %w", mapErr))
			} else if replacementName != nil {
				r.SetKind(*replacementName)
			}

			for i, arg := range r.Args() {
				// Only check the first arg - this supports the maybe(java_library, ...) pattern,
				// but avoids potential false positives from other uses of symbols.
				if i != 0 {
					break
				}
				if ident, ok := arg.(*build.Ident); ok {
					// Don't allow re-mapping symbols that aren't known loads of a plugin.
					if _, knownKind := kinds[ident.Name]; !knownKind {
						continue
					}
					if replacementName, mapErr := maybeRecordReplacement(ident.Name); mapErr != nil {
						errs = append(errs, fmt.Errorf("looking up mapped kind: %w", mapErr))
					} else if replacementName != nil {
						if err := r.UpdateArg(i, &build.Ident{Name: *replacementName}); err != nil {
							log.Panicf("%s: %v", rel, err)
						}
					}
				}
			}
		}
		for _, r := range empty {
			if repl, ok := c.KindMap[r.Kind()]; ok {
				mappedKindInfo[repl.KindName] = kinds[r.Kind()]
				mappedKinds = append(mappedKinds, repl)
				mrslv.MappedKind(rel, repl)
				r.SetKind(repl.KindName)
			}
		}

		// Rules have had map_kind applied above, so the aliased kinds must be
		// expressed in terms of the mapped kind names before merging.
		aliasedKinds, aliasErr := resolveAliasMap(c.AliasMap, c.KindMap)
		if aliasErr != nil {
			errs = append(errs, fmt.Errorf("looking up mapped kind: %w", aliasErr))
		}

		// Insert or merge rules into the build file.
		if f == nil {
			f = rule.EmptyFile(filepath.Join(dir, c.DefaultBuildFileName()), rel)
			for _, r := range gen {
				r.Insert(f)
			}
		} else {
			if err := merger.MergeFile(merger.MergeFileArgs{
				File:         f,
				Empty:        empty,
				Gen:          gen,
				Phase:        merger.PreResolve,
				GetKindInfo:  makeGetKindInfo(unionKindInfoMaps(kinds, mappedKindInfo)),
				AliasedKinds: aliasedKinds,
			}); err != nil {
				if !errHandler.handle(nil, err) {
					return walk.WalkFuncResult{}, errHandler.exitError()
				}
			}
		}
		if gr != nil {
			err := gr.collect(ctx, collectArgs{
				c:            c,
				f:            f,
				gen:          gen,
				getKindInfo:  makeGetKindInfo(unionKindInfoMaps(kinds, mappedKindInfo)),
				aliasedKinds: aliasedKinds,
				languages:    slices.Collect(filterLanguages(c, languages)),
			})
			if err != nil && !errHandler.handle(nil, err) {
				return walk.WalkFuncResult{}, errHandler.exitError()
			}
		}
		visits = append(visits, visitRecord{
			pkgRel:         rel,
			c:              c,
			rules:          gen,
			empty:          empty,
			file:           f,
			mappedKinds:    mappedKinds,
			mappedKindInfo: mappedKindInfo,
			aliasedKinds:   aliasedKinds,
		})

		// Add library rules to the dependency resolution table.
		if c.IndexLibraries {
			for _, r := range f.Rules {
				if err := ruleIndex.AddRule(ctx, c, r, f); err != nil {
					if !errHandler.handle(nil, err) {
						return walk.WalkFuncResult{}, errHandler.exitError()
					}
				}
			}
		}

		return walk.WalkFuncResult{RelsToVisit: relsToVisit}, errors.Join(errs...)
	})

	for _, lang := range languages {
		if err := lang.OnResolve(ctx); err != nil {
			if !errHandler.handle(lang, err) {
				return errHandler.exitError()
			}
		}
	}

	if walkErr != nil {
		if !errHandler.handle(nil, walkErr) {
			return errHandler.exitError()
		}
	}

	// Finish building the index for dependency resolution.
	ruleIndex.Finish()

	// Resolve dependencies.
	rc, cleanupRc := repo.NewRemoteCache(uc.repos)
	defer func() {
		if cerr := cleanupRc(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	if err = maybePopulateRemoteCacheFromGoMod(c, rc); err != nil {
		if !errHandler.handle(nil, err) {
			return errHandler.exitError()
		}
	}
	resolveRule := func(v visitRecord, r *rule.Rule) bool {
		from := label.New(c.RepoName, v.pkgRel, r.Name())
		if rslv := mrslv.Resolver(r, v.pkgRel); rslv != nil {
			err := rslv.Resolve(ctx, resolve.ResolveArgs{
				Config:      v.c,
				Index:       ruleIndex,
				Rule:        r,
				From:        from,
				RemoteCache: rc,
				Cache:       cache,
				Imports:     r.PrivateAttr(importsPrivateAttr),
			})
			if err != nil {
				return errHandler.handle(rslv, err)
			}
		}
		return true
	}
	// In graph mode, all rules are resolved or materialized before any file
	// is merged, since the graph must be complete first. Otherwise, each
	// directory is resolved and merged in turn, as before the build graph.
	if gr != nil && !gr.resolve(ctx, graphResolveArgs{
		visits:      visits,
		finders:     finders,
		ruleIndex:   ruleIndex,
		kinds:       kinds,
		resolveRule: resolveRule,
		uc:          uc,
		eh:          errHandler,
	}) {
		return errHandler.exitError()
	}
	for _, v := range visits {
		if gr == nil {
			for _, r := range v.rules {
				if !resolveRule(v, r) {
					return errHandler.exitError()
				}
			}
		}
		if err := merger.MergeFile(merger.MergeFileArgs{
			File:         v.file,
			Empty:        v.empty,
			Gen:          v.rules,
			Phase:        merger.PostResolve,
			GetKindInfo:  makeGetKindInfo(unionKindInfoMaps(kinds, v.mappedKindInfo)),
			AliasedKinds: v.aliasedKinds,
		}); err != nil {
			if !errHandler.handle(nil, err) {
				return errHandler.exitError()
			}
		}
	}

	// Emit merged files.
	if errHandler.failed {
		return errHandler.exitError()
	}

	loadFixer := merger.NewLoadFixer(loads)
	for _, v := range visits {
		if len(v.mappedKinds) == 0 {
			loadFixer.Fix(v.file)
		} else {
			merger.NewLoadFixer(applyKindMappings(v.mappedKinds, loads)).Fix(v.file)
		}
		if err := uc.emit(v.c, v.file); err != nil {
			if !errHandler.handle(nil, err) {
				return errHandler.exitError()
			}
		}
	}
	if uc.patchPath != "" {
		if err := os.WriteFile(uc.patchPath, uc.patchBuffer.Bytes(), 0o666); err != nil {
			if !errHandler.handle(nil, err) {
				return errHandler.exitError()
			}
		}
	}

	for _, lang := range languages {
		if err := lang.OnFinish(ctx); err != nil {
			if !errHandler.handle(nil, err) {
				return errHandler.exitError()
			}
		}
	}

	return errHandler.exitError()
}

// lookupMapKindReplacement finds a mapped replacement for rule kind `kind`, resolving transitively.
// i.e. if go_library is mapped to custom_go_library, and custom_go_library is mapped to other_go_library,
// looking up go_library will return other_go_library.
// It returns an error on a loop, and may return nil if no remapping should be performed.
func lookupMapKindReplacement(kindMap map[string]config.MappedKind, kind string) (*config.MappedKind, error) {
	var mapped *config.MappedKind
	seenKinds := make(map[string]struct{})
	seenKindPath := []string{kind}
	for {
		replacement, ok := kindMap[kind]
		if !ok {
			break
		}

		seenKindPath = append(seenKindPath, replacement.KindName)
		if _, alreadySeen := seenKinds[replacement.KindName]; alreadySeen {
			return nil, fmt.Errorf("found loop of map_kind replacements: %s", strings.Join(seenKindPath, " -> "))
		}

		seenKinds[replacement.KindName] = struct{}{}
		mapped = &replacement
		if kind == replacement.KindName {
			break
		}

		kind = replacement.KindName
	}

	return mapped, nil
}

// resolveAliasMap returns a copy of aliasMap in which each wrapped kind has
// been replaced by its map_kind replacement, if it has one.
//
// alias_kind names the kind that a wrapper macro stands in for using the kind's
// original name (e.g. "go_test"), but map_kind may rewrite that same kind to
// another name (e.g. "go_custom_test"). By the time rules are merged, generated
// rules carry the mapped name, so the two directives only agree if the alias
// targets are mapped as well. See #2313.
func resolveAliasMap(aliasMap map[string]string, kindMap map[string]config.MappedKind) (map[string]string, error) {
	resolved := make(map[string]string, len(aliasMap))
	var errs []error
	// Iterate in a stable order so that any reported errors are deterministic.
	for _, alias := range slices.Sorted(maps.Keys(aliasMap)) {
		wrappedKind := aliasMap[alias]
		repl, err := lookupMapKindReplacement(kindMap, wrappedKind)
		if err != nil {
			errs = append(errs, err)
		} else if repl != nil {
			wrappedKind = repl.KindName
		}
		resolved[alias] = wrappedKind
	}
	return resolved, errors.Join(errs...)
}

func newFixUpdateConfiguration(
	wd string,
	args []string,
	flagExts []compat.FlagConfigurer,
) (*config.Config, error) {
	c := config.New()
	c.WorkDir = wd

	fs := flag.NewFlagSet("gazelle", flag.ContinueOnError)
	// Flag will call this on any parse error. Don't print usage unless
	// -h or -help were passed explicitly.
	fs.Usage = func() {}

	// TODO(v2): stop accepting subcommands. We could check MajorVersion here,
	// but then the gazelle macro and gazelle_binary rule need to know whether
	// to pass subcommands or not, which requires a change in user interface.
	// It's better to remove the functionality after v1 is branched.
	cmdName := "update"
	isSubCommand := false
	if len(args) > 0 {
		switch args[0] {
		case "fix":
			cmdName = "fix"
			args = args[1:]
			isSubCommand = true
		case "update":
			args = args[1:]
			isSubCommand = true
		}
	}

	for _, flagExts := range flagExts {
		flagExts.RegisterFlags(fs, cmdName, c)
	}

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			if isSubCommand {
				printFixUpdateUsage(fs)
			} else {
				printUsage(fs)
			}
			return nil, err
		}
		// flag already prints the error; don't print it again.
		log.Fatal("Try -help for more information.")
	}

	for _, flagExt := range flagExts {
		if err := flagExt.CheckFlags(fs, c); err != nil {
			return nil, err
		}
	}

	return c, nil
}

// printUsage prints the main help text for gazelle v2.
func printUsage(fs *flag.FlagSet) {
	fmt.Fprint(os.Stderr, `usage: gazelle [flags...] [dirs...]

Gazelle generates and updates Bazel BUILD files. It can be extended to support
various languages and rule sets like Go, JavaScript, C++, Python and more.
For information on setting up Gazelle, visit
https://github.com/bazel-contrib/bazel-gazelle/blob/master/README.md.

Gazelle is usually built and executed with 'bazel run'. These instructions
assume the 'gazelle' target is '//:gazelle'.

To run Gazelle across all directories in a Bazel project:

    bazel run //:gazelle

Gazelle's command line arguments are directories where BUILD files should be
generated. When run without arguments, Gazelle starts at the repository root
and recurses into subdirectories by default (-r=auto). When directories are
specified, Gazelle updates those directories only and does not recurse into
subdirectories by default. Gazelle may still read files in other directories
to load configuration or search for libraries.

To run Gazelle in specific directories, for example, after source files changed:

    bazel run //:gazelle -- path/to/dir1 path/to/dir2

To make Gazelle print changes it would make without actually updating files:

    bazel run //:gazelle -- -mode=diff

FLAGS:

Most flags can also be written as directives (top-level BUILD file comments
starting with '# gazelle:'). Use directives instead of flags when possible.
For a list of directives, refer to
https://github.com/bazel-contrib/bazel-gazelle/blob/master/gazelle-reference.md#directives.

`)
	fs.PrintDefaults()
}

// printFixUpdateUsage prints the help text for the gazelle v1 'fix' and
// 'update' subcommands.
func printFixUpdateUsage(fs *flag.FlagSet) {
	fmt.Fprint(os.Stderr, `usage: gazelle [fix|update] [flags...] [package-dirs...]

The update command creates new build files and update existing BUILD files
when needed.

The fix command also creates and updates build files, and in addition, it may
make potentially breaking updates to usage of rules. For example, it may
delete obsolete rules or rename existing rules.

There are several output modes which can be selected with the -mode flag. The
output mode determines what Gazelle does with updated BUILD files.

  fix (default) - write updated BUILD files back to disk.
  print - print updated BUILD files to stdout.
  diff - diff updated BUILD files against existing files in unified format.

Gazelle accepts a list of paths to Go package directories to process (defaults
to the working directory if none are given). It recursively traverses
subdirectories. All directories must be under the directory specified by
-repo_root; if -repo_root is not given, this is the directory containing the
WORKSPACE file.

FLAGS:

`)
	fs.PrintDefaults()
}

func fixRepoFiles(c *config.Config, loads []rule.LoadInfo) error {
	uc := getUpdateConfig(c)
	if !c.ShouldFix {
		return nil
	}
	shouldFix := false
	for _, d := range uc.dirs {
		if d == c.RepoRoot {
			shouldFix = true
			break
		}
	}
	if !shouldFix {
		return nil
	}

	loadFixer := merger.NewLoadFixer(loads)
	for _, f := range uc.workspaceFiles {
		loadFixer.Fix(f)
		workspaceFile := wspace.FindWORKSPACEFile(c.RepoRoot)

		if f.Path == workspaceFile {
			if err := merger.CheckGazelleLoaded(f); err != nil {
				return err
			}
		}
		if err := uc.emit(c, f); err != nil {
			return err
		}
	}
	return nil
}

func isDescendingDir(dir, root string) bool {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return !strings.HasPrefix(rel, "..")
}

func findOutputPath(c *config.Config, f *rule.File) string {
	if c.ReadBuildFilesDir == "" && c.WriteBuildFilesDir == "" {
		return f.Path
	}
	baseDir := c.WriteBuildFilesDir
	if c.WriteBuildFilesDir == "" {
		baseDir = c.RepoRoot
	}
	outputDir := filepath.Join(baseDir, filepath.FromSlash(f.Pkg))
	defaultOutputPath := filepath.Join(outputDir, c.DefaultBuildFileName())
	ents, err := os.ReadDir(outputDir)
	if err != nil {
		// Ignore error. Directory probably doesn't exist.
		return defaultOutputPath
	}
	outputPath := rule.MatchBuildFile(outputDir, c.ValidBuildFileNames, ents)
	if outputPath == "" {
		return defaultOutputPath
	}
	return outputPath
}

// maybePopulateRemoteCacheFromGoMod reads go.mod and adds a root to rc for each
// module requirement. This lets the Go extension avoid a network lookup for
// unknown imports with -external=external, and it lets dependency resolution
// succeed with -external=static when it might not otherwise.
//
// This function does not override roots added from WORKSPACE (or some other
// configuration file), but it's useful when there is no such file. In most
// cases, a user of Gazelle with indirect Go dependencies does not need to add
// '# gazelle:repository' or '# gazelle:repository_macro' directives to their
// WORKSPACE file. This need was frustrating for developers in non-Go
// repositories with go_repository dependencies declared in macros. It wasn't
// obvious that Gazelle was missing these.
//
// This function is regrettably Go specific and does not belong here, but it
// can't be moved to //language/go until //repo is broken up and moved there.
func maybePopulateRemoteCacheFromGoMod(c *config.Config, rc *repo.RemoteCache) error {
	haveGo := false
	for name := range c.Exts {
		if name == "go" {
			haveGo = true
			break
		}
	}
	if !haveGo {
		return nil
	}

	goModPath := filepath.Join(c.RepoRoot, "go.mod")
	if _, err := os.Stat(goModPath); err != nil {
		return nil
	}

	return rc.PopulateFromGoMod(goModPath)
}

const (
	// langPrivateAttr is the name of a private attribute set on each generated
	// or empty rule, pointing to the language.Lanugage extension that
	// generated it.
	langPrivateAttr = "_gazelle_lang"

	// kindPrivateAttr is the name of a private attribute set of each generated
	// or empty rule, pointing to the rule.KindInfo returned by its extension's
	// Kinds() method, if any.
	kindPrivateAttr = "_gazelle_kind"

	// importsPrivateAttr is the name of a private attribute set on a generated
	// rule with the corresponding value from GenerateResult.Imports, if set.
	// Not named "_gazelle_imports" because that name is exposed in v1
	// config/constants.go, and language/go and language/proto both use it
	// heavily. Other languages probably do, too.
	importsPrivateAttr = "_gazelle_update_imports"
)

func unionKindInfoMaps(a, b map[string]rule.KindInfo) map[string]rule.KindInfo {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	result := make(map[string]rule.KindInfo, len(a)+len(b))
	for k, v := range a {
		result[k] = v
	}
	for k, v := range b {
		result[k] = v
	}
	return result
}

// makeGetKindInfo returns a function that may be used with merger.MergeFile
// for retrieving KindInfo for a rule. If the rule is generated, the function
// returns KindInfo that was attached to a private attribute. If the rule
// already existed, the function returns info based on the given kind map.
// This allows multiple extensions to generate rules of the same kind.
func makeGetKindInfo(kinds map[string]rule.KindInfo) func(*rule.Rule) rule.KindInfo {
	return func(r *rule.Rule) rule.KindInfo {
		kind, ok := r.PrivateAttr(kindPrivateAttr).(rule.KindInfo)
		if ok {
			return kind
		}
		return kinds[r.Kind()]
	}
}

// legacyWorkspaceRepoNames maps Bazel module names from rule.KindInfo.LoadedFrom to
// well-known WORKSPACE external repository names. Used only when MODULE.bazel does
// not define an apparent name.
var legacyWorkspaceRepoNames = map[string]string{
	"gazelle":  "bazel_gazelle",
	"protobuf": "com_google_protobuf",
	"rules_go": "io_bazel_rules_go",
}

// AddKindToLoadList synthesizes rule.LoadInfo for a kind and adds it to loads
// if load information is set in rule.KindInfo. v1 extensions don't need this
// because they are expected to implement Load or ApparentLoads. v2 extensions
// do need this because they are expected to populate rule.KindInfo.
//
// Exported for use in //cmd/gazelle:update-repos.go and in tests.
func AddKindToLoadList(c *config.Config, loads []rule.LoadInfo, kind rule.KindInfo) []rule.LoadInfo {
	if kind.LoadedFrom == label.NoLabel || kind.Name == "" {
		// Skip if load information is not set. KindInfo only included load information
		// after v2, so v1 extensions are not expected to set these fields.
		return loads
	}
	for i := range loads {
		if slices.Contains(loads[i].Symbols, kind.Name) {
			return loads
		}
	}
	moduleName := kind.LoadedFrom.Repo
	if apparent := c.ModuleToApparentName(moduleName); apparent != "" {
		kind.LoadedFrom.Repo = apparent
	} else if legacy, ok := legacyWorkspaceRepoNames[moduleName]; ok {
		kind.LoadedFrom.Repo = legacy
	}
	loadedFrom := kind.LoadedFrom.String()
	for i := range loads {
		if loads[i].Name == loadedFrom {
			if !slices.Contains(loads[i].Symbols, kind.Name) {
				loads[i].Symbols = append(loads[i].Symbols, kind.Name)
			}
			return loads
		}
	}
	return append(loads, rule.LoadInfo{
		Name:    loadedFrom,
		Symbols: []string{kind.Name},
	})
}

// applyKindMappings returns a copy of LoadInfo that includes c.KindMap.
func applyKindMappings(mappedKinds []config.MappedKind, loads []rule.LoadInfo) []rule.LoadInfo {
	if len(mappedKinds) == 0 {
		return loads
	}

	// Add new RuleInfos or replace existing ones with merged ones.
	mappedLoads := make([]rule.LoadInfo, len(loads))
	copy(mappedLoads, loads)
	for _, mappedKind := range mappedKinds {
		mappedLoads = appendOrMergeKindMapping(mappedLoads, mappedKind)
	}
	return mappedLoads
}

// appendOrMergeKindMapping adds LoadInfo for the given replacement.
func appendOrMergeKindMapping(mappedLoads []rule.LoadInfo, mappedKind config.MappedKind) []rule.LoadInfo {
	// If mappedKind.KindLoad already exists in the list, create a merged copy.
	for i, load := range mappedLoads {
		if load.Name == mappedKind.KindLoad {
			mappedLoads[i].Symbols = append(load.Symbols, mappedKind.KindName)
			return mappedLoads
		}
	}

	// Add a new LoadInfo.
	return append(mappedLoads, rule.LoadInfo{
		Name:    mappedKind.KindLoad,
		Symbols: []string{mappedKind.KindName},
	})
}

func isDirErr(err error) bool {
	var pe *os.PathError
	return errors.As(err, &pe) && pe.Err == syscall.EISDIR
}

type errorHandler struct {
	// If strict is true, errors at the Error level cause the failed flag
	// to be set.
	strict bool

	// If failed is set, Gazelle should skip writing BUILD files and exit
	// with a failed status.
	failed bool
}

// handle logs errors and tracks failure.
//
// handle returns true if Gazelle can continue working, false if Gazelle should
// stop immediately.
func (eh *errorHandler) handle(lang any, err error) bool {
	var langName string
	if withName, ok := lang.(language.Language); ok {
		langName = withName.Name()
	}
	var errsToHandle []error
	if joinedErrs, ok := err.(interface{ Unwrap() []error }); ok {
		errsToHandle = joinedErrs.Unwrap()
	} else {
		errsToHandle = []error{err}
	}
	canContinue := true
	for _, err := range errsToHandle {
		if errors.Is(err, ExitError) {
			eh.failed = true
			continue
		}
		severity := gzerrors.Error
		if sevErr := (*gzerrors.SeverityError)(nil); errors.As(err, &sevErr) {
			severity = sevErr.Severity
		}
		if severity == gzerrors.Critical || (severity == gzerrors.Error && eh.strict) {
			eh.failed = true
		}
		if severity == gzerrors.Critical {
			canContinue = false
		}
		severityPrefix := ""
		if severity != gzerrors.Error {
			// Only print severity if not "error".
			// Most errors are "error", so it's a little noisy. It would also break
			// lots of overly sensitive integration tests.
			severityPrefix = ": " + severity.String()
		}
		langPrefix := ""
		if langName != "" {
			langPrefix = ": " + langName
		}
		log.Printf("%s%s%v", severityPrefix, langPrefix, err)
	}
	return canContinue
}

func (eh *errorHandler) exitError() error {
	if eh.failed {
		return ExitError
	}
	return nil
}

// filterLanguages returns the subset of input languages that pass the config's
// filter, if any. Gazelle should not generate rules for languages not returned.
func filterLanguages(c *config.Config, langs []compat.CompleteLanguage) iter.Seq[compat.CompleteLanguage] {
	if len(c.Langs) == 0 {
		return slices.Values(langs)
	}

	return func(yield func(compat.CompleteLanguage) bool) {
		for _, lang := range langs {
			if slices.Contains(c.Langs, lang.Name()) {
				if !yield(lang) {
					return
				}
			}
		}
	}
}
