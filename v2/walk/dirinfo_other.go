//go:build !linux

package walk

import (
	"io/fs"
	"os"

	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
)

type dirFDHandle struct {
	fd int
}

func (h *dirFDHandle) acquire() {}
func (h *dirFDHandle) release() {}

func limitWalkReadWorkers(workers int) int { return min(workers, 4) }

func canLendWalkDirFD() bool { return false }

func readDirAndBuildFileAt(_ *dirFDHandle, _, dir string, wc *walkConfig, readBuildFilesDir, pkg string, _ bool) ([]fs.DirEntry, *rule.File, *dirFDHandle, error, error) {
	entries, dirErr := os.ReadDir(dir)
	bf, bfErr := loadBuildFile(wc, readBuildFilesDir, pkg, dir, entries)
	return entries, bf, nil, dirErr, bfErr
}
