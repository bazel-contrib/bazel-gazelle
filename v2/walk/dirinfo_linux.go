//go:build linux

package walk

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
)

const (
	atFDCWD                = -100
	defaultOpenWalkDirFDs  = 512
	maxOpenWalkDirFDsCap   = 8192
	walkFDParentReserveCap = 256
)

var (
	openWalkDirFDs      atomic.Int32
	walkFDBudgetOnce    sync.Once
	walkFDBudget        int32 = defaultOpenWalkDirFDs
	walkFDPrefetchLimit int32 = defaultOpenWalkDirFDs - walkFDParentReserveCap
	walkReadSlots       chan struct{}
)

func initWalkFDBudget() {
	walkFDBudgetOnce.Do(func() {
		var rl syscall.Rlimit
		readLimit := defaultOpenWalkDirFDs
		if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil && rl.Cur > 0 {
			b := rl.Cur / 4
			if b < 1 {
				b = 1
			} else if b > maxOpenWalkDirFDsCap {
				b = maxOpenWalkDirFDsCap
			}
			walkFDBudget = int32(b)
			readLimit = max(1, min(defaultOpenWalkDirFDs, (int(min(rl.Cur, 1<<20))-int(walkFDBudget)-16)/2))
		}
		reserve := walkFDBudget / 2
		if reserve > walkFDParentReserveCap {
			reserve = walkFDParentReserveCap
		}
		walkFDPrefetchLimit = walkFDBudget - reserve
		walkReadSlots = make(chan struct{}, readLimit)
	})
}

func canLendWalkDirFD() bool {
	return openWalkDirFDs.Load() < walkFDPrefetchLimit
}

// dirFDHandle wraps an open directory FD shared across child opens and
// background file prefetchers. It closes automatically when refs reaches 0.
type dirFDHandle struct {
	fd   int
	file *os.File
	refs atomic.Int32
}

func (h *dirFDHandle) acquire() {
	if h != nil {
		h.refs.Add(1)
	}
}

func (h *dirFDHandle) release() {
	if h != nil && h.refs.Add(-1) == 0 {
		h.file.Close()
		openWalkDirFDs.Add(-1)
	}
}

var (
	buildFileBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 32768)
			return &b
		},
	}
)

func limitWalkReadWorkers(workers int) int {
	initWalkFDBudget()
	return min(workers, cap(walkReadSlots))
}

func readDirFD(file *os.File) ([]fs.DirEntry, error) {
	entries, err := file.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
}

func readFileAt(dirfd int, fullPath, name string) ([]byte, error) {
	fd, err := syscall.Openat(dirfd, name, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	for err == syscall.EINTR {
		fd, err = syscall.Openat(dirfd, name, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	}
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: fullPath, Err: err}
	}
	defer syscall.Close(fd)

	bufPtr := buildFileBufPool.Get().(*[]byte)
	buf := *bufPtr
	defer buildFileBufPool.Put(bufPtr)

	off := 0
	for off < len(buf) {
		n, rerr := syscall.Read(fd, buf[off:])
		if rerr == syscall.EINTR {
			continue
		}
		if rerr != nil {
			return nil, &os.PathError{Op: "read", Path: fullPath, Err: rerr}
		}
		if n == 0 {
			out := make([]byte, off)
			copy(out, buf[:off])
			return out, nil
		}
		off += n
	}

	// File >= 32 KB: fstat for exact remaining capacity and read to EOF.
	var st syscall.Stat_t
	capSize := off * 2
	if ferr := syscall.Fstat(fd, &st); ferr == nil && st.Size > int64(off) && st.Size < 1<<30 {
		capSize = int(st.Size) + 1
	}
	out := make([]byte, off, capSize)
	copy(out, buf[:off])
	for {
		n, rerr := syscall.Read(fd, buf)
		if rerr == syscall.EINTR {
			continue
		}
		if n > 0 {
			out = append(out, buf[:n]...)
		}
		if rerr != nil {
			return nil, &os.PathError{Op: "read", Path: fullPath, Err: rerr}
		}
		if n == 0 {
			return out, nil
		}
	}
}

// readDirAndBuildFileAt reads dir's entries and loads its build file (if any)
// using a single open directory file descriptor on Linux. When parentFD is
// non-nil, openName is opened relative to parentFD to avoid re-walking the
// full path from the root. When keepFD is true and open directory FDs are
// within budget, the open FD is returned as a refcounted handle.
func readDirAndBuildFileAt(parentFD *dirFDHandle, openName, dir string, wc *walkConfig, readBuildFilesDir, pkg string, keepFD bool) ([]fs.DirEntry, *rule.File, *dirFDHandle, error, error) {
	initWalkFDBudget()
	// Canceled walks can leave background reads running in older caches.
	// Their active descriptors share this allowance with subsequent walks.
	walkReadSlots <- struct{}{}
	defer func() { <-walkReadSlots }()

	if readBuildFilesDir != "" {
		entries, dirErr := os.ReadDir(dir)
		bf, bfErr := loadBuildFile(wc, readBuildFilesDir, pkg, dir, entries)
		return entries, bf, nil, dirErr, bfErr
	}

	var dfd int
	var err error
	if parentFD != nil {
		dfd, err = syscall.Openat(parentFD.fd, openName, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		for err == syscall.EINTR {
			dfd, err = syscall.Openat(parentFD.fd, openName, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		}
	} else {
		dfd, err = syscall.Openat(atFDCWD, dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		for err == syscall.EINTR {
			dfd, err = syscall.Openat(atFDCWD, dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		}
	}
	if err != nil {
		return nil, nil, nil, &os.PathError{Op: "open", Path: dir, Err: err}, nil
	}
	dirFile := os.NewFile(uintptr(dfd), dir)
	closeFD := true
	defer func() {
		if closeFD {
			dirFile.Close()
		}
	}()

	entries, dirErr := readDirFD(dirFile)
	var buildName string
	for _, name := range wc.validBuildFileNames {
		for _, ent := range entries {
			if ent.Name() == name && !ent.IsDir() {
				buildName = name
				break
			}
		}
		if buildName != "" {
			break
		}
	}
	var bf *rule.File
	var bfErr error
	if buildName != "" {
		fullPath := dir + "/" + buildName
		data, readErr := readFileAt(dfd, fullPath, buildName)
		if readErr != nil {
			bfErr = readErr
		} else {
			bf, bfErr = rule.LoadData(fullPath, pkg, data)
		}
	}

	if keepFD && dirErr == nil {
		initWalkFDBudget()
		if openWalkDirFDs.Add(1) <= walkFDBudget {
			h := &dirFDHandle{fd: dfd, file: dirFile}
			h.refs.Store(1)
			closeFD = false
			return entries, bf, h, dirErr, bfErr
		}
		openWalkDirFDs.Add(-1)
	}
	return entries, bf, nil, dirErr, bfErr
}
