package walk

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
)

// DirInfo holds all the information about a directory that Walk needs.
type DirInfo struct {
	// Subdirs and RegularFiles hold the names of subdirectories and regular files
	// that are not ignored or excluded.
	// GenFiles is a list of generated files, named in "out" or "outs" attributes
	// of targets in the directory's build file.
	// The content of these slices must not be modified.
	Subdirs, RegularFiles, GenFiles []string

	// File is the directory's build File. May be nil if the build File doesn't
	// exist or contains errors.
	File *rule.File

	// config is the configuration used by Configurer. We may precompute this
	// before Configure is called to parallelize directory traversal without
	// visiting excluded subdirectories.
	config *walkConfig
	// lookupSafe includes this directory and every loaded ancestor.
	lookupSafe bool
}

// load reads directory info for rel, a slash-separated path relative to
// the repo root.
//
// Do not call this method directly. Call Cache.GetDirInfo instead to avoid
// redundant I/O.
//
// load must be called on the parent directory first, and the result must be
// stored in the cache unless rel is "" (repo root).
//
// load may return partial results with an error. For example, if the
// directory's build file contains a syntax error, the contents of the
// directory are still returned.
func (c *Cache) load(rel string) (DirInfo, error) {
	info, handle, err := c.loadWithParent(rel, nil, "", false)
	if handle != nil {
		handle.release()
	}
	return info, err
}

func (c *Cache) loadWithParent(rel string, parentFD *dirFDHandle, openName string, keepFD bool) (DirInfo, *dirFDHandle, error) {
	info := DirInfo{lookupSafe: true}
	var errs []error
	dir := filepath.Join(c.rootConfig.RepoRoot, rel)

	var parentConfig *walkConfig
	if rel == "" {
		parentConfig = getWalkConfig(c.rootConfig)
	} else {
		parentRel := path.Dir(rel)
		if parentRel == "." {
			parentRel = ""
		}
		parentInfo, parentErr := c.getLoaded(parentRel)
		info.lookupSafe = parentErr == nil && parentInfo.lookupSafe
		parentConfig = parentInfo.config
	}

	entries, buildFile, handle, dirErr, buildErr := readDirAndBuildFileAt(parentFD, openName, dir, parentConfig, c.rootConfig.ReadBuildFilesDir, rel, keepFD)
	info.File = buildFile
	if dirErr != nil {
		errs = append(errs, dirErr)
	}
	if buildErr != nil {
		errs = append(errs, buildErr)
	}

	// Expand directive_file directives before configureForWalk so that
	// directives loaded from external files (including walk directives like
	// exclude and ignore) are visible to all configurers.
	if info.File != nil {
		if err := expandDirectiveFiles(info.File, c.rootConfig.RepoRoot); err != nil {
			errs = append(errs, err)
		}
	}

	info.config = configureForWalk(parentConfig, rel, info.File)
	if info.config.isExcludedDir(rel) {
		info.lookupSafe = false
		// Build file excludes the current directory. Ignore contents.
		entries = nil
	}

	for _, e := range entries {
		// rel is clean, and directory entry names cannot contain '/'.
		entryRel := e.Name()
		if rel != "" && rel != "." {
			entryRel = rel + "/" + entryRel
		}
		e = maybeResolveSymlink(info.config, dir, entryRel, e)
		if e.IsDir() && !info.config.isExcludedDir(entryRel) {
			info.Subdirs = append(info.Subdirs, e.Name())
		} else if !e.IsDir() && !info.config.isExcludedFile(entryRel) {
			info.RegularFiles = append(info.RegularFiles, e.Name())
		}
	}

	info.GenFiles = findGenFiles(info.config, info.File)

	// Reduce cap of each slice to len, so that if the caller appends, they'll
	// need to copy to a new backing array. This is defensive: it prevents
	// multiple callers from overwriting the same backing array.
	info.RegularFiles = slices.Clip(info.RegularFiles)
	info.Subdirs = slices.Clip(info.Subdirs)
	info.GenFiles = slices.Clip(info.GenFiles)

	err := errors.Join(errs...)
	info.lookupSafe = info.lookupSafe && err == nil
	return info, handle, err
}

// expandDirectiveFiles scans f.Directives for "directive_file" entries, loads
// the referenced files, and replaces each "directive_file" entry with the
// directives parsed from that file. Directives from the external file are
// inserted at the position of the directive_file entry, preserving ordering so
// that later inline directives can override earlier external ones.
//
// Paths in directive_file values are resolved relative to the directory
// containing the BUILD file (i.e., the package directory). The loaded
// directives behave as if they were written inline in that BUILD file.
// Directive files may not themselves contain directive_file entries (no
// recursion); any such entries are reported as errors.
func expandDirectiveFiles(f *rule.File, repoRoot string) error {
	hasDirectiveFile := false
	for _, d := range f.Directives {
		if d.Key == "directive_file" {
			hasDirectiveFile = true
			break
		}
	}
	if !hasDirectiveFile {
		return nil
	}

	pkgDir := filepath.Join(repoRoot, filepath.FromSlash(f.Pkg))

	var expanded []rule.Directive
	var errs []error
	for _, d := range f.Directives {
		if d.Key != "directive_file" {
			expanded = append(expanded, d)
			continue
		}
		filePath := filepath.Join(pkgDir, filepath.FromSlash(d.Value))
		loaded, err := rule.ParseDirectivesFromFile(filePath)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", f.Path, err))
			continue
		}
		for _, ld := range loaded {
			if ld.Key == "directive_file" {
				errs = append(errs, fmt.Errorf("%s: directive_file in %s: recursive directive_file is not supported", f.Path, d.Value))
				continue
			}
			expanded = append(expanded, ld)
		}
	}
	f.Directives = expanded
	return errors.Join(errs...)
}

// populateCache loads directory information in a parallel tree traversal.
// This has no semantic effect but should speed up I/O.
//
// populateCache should only be called when recursion is enabled. It avoids
// traversing excluded subdirectories.
func (w *walker) populateCache(mode Mode) {
	numWorkers := runtime.GOMAXPROCS(0) * 2
	if numWorkers < 6 {
		numWorkers = 6
	}
	numWorkers = limitWalkReadWorkers(numWorkers)
	type task struct {
		rel          string
		baseName     string
		parentFD     *dirFDHandle
		updateParent bool
	}
	var (
		mu      sync.Mutex
		cond    = sync.NewCond(&mu)
		stack   = []task{{rel: "", updateParent: false}}
		pending = 1
	)

	var wg sync.WaitGroup
	wg.Add(numWorkers)
	for range numWorkers {
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				for len(stack) == 0 && pending > 0 {
					cond.Wait()
				}
				if len(stack) == 0 {
					mu.Unlock()
					return
				}
				n := len(stack) - 1
				t := stack[n]
				stack[n] = task{}
				stack = stack[:n]
				mu.Unlock()

				var dirH *dirFDHandle
				info, err := w.cache.getWithLoader(t.rel, func(rel string) (DirInfo, error) {
					var di DirInfo
					var lerr error
					di, dirH, lerr = w.cache.loadWithParent(rel, t.parentFD, t.baseName, true)
					return di, lerr
				})
				if t.parentFD != nil {
					t.parentFD.release()
					t.parentFD = nil
				}

				added := 0
				if err == nil {
					shouldUpdate := w.shouldUpdate(mode, t.rel, t.updateParent)

					if len(info.Subdirs) > 0 {
						// Push children in reverse order so LIFO pops match Walk DFS order.
						mu.Lock()
						for i := len(info.Subdirs) - 1; i >= 0; i-- {
							sub := info.Subdirs[i]
							subdirRel := path.Join(t.rel, sub)
							if w.shouldVisit(mode, subdirRel, shouldUpdate) {
								if dirH != nil {
									dirH.acquire()
								}
								stack = append(stack, task{
									rel:          subdirRel,
									baseName:     sub,
									parentFD:     dirH,
									updateParent: shouldUpdate,
								})
								added++
							}
						}
						pending += added - 1
						if pending == 0 {
							cond.Broadcast()
						} else if added == 1 {
							cond.Signal()
						} else if added > 1 {
							cond.Broadcast()
						}
						mu.Unlock()
					}
				}
				if dirH != nil {
					dirH.release()
				}
				if err != nil || len(info.Subdirs) == 0 {
					mu.Lock()
					pending--
					if pending == 0 {
						cond.Broadcast()
					}
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
}
