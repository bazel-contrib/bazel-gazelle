//go:build linux

package walk

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/bazel-contrib/bazel-gazelle/v2/rule"
)

const (
	atFDCWD                = -100
	defaultOpenWalkDirFDs  = 512
	minOpenWalkDirFDs      = 256
	maxOpenWalkDirFDsCap   = 8192
	walkFDParentReserveCap = 256
)

var (
	openWalkDirFDs      atomic.Int32
	walkFDBudgetOnce    sync.Once
	walkFDBudget        int32 = defaultOpenWalkDirFDs
	walkFDPrefetchLimit int32 = defaultOpenWalkDirFDs - walkFDParentReserveCap
)

func initWalkFDBudget() {
	walkFDBudgetOnce.Do(func() {
		var rl syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil && rl.Cur > 0 {
			b := rl.Cur / 4
			if b < 1 {
				b = 1
			} else if b > maxOpenWalkDirFDsCap {
				b = maxOpenWalkDirFDsCap
			}
			walkFDBudget = int32(b)
		}
		reserve := walkFDBudget / 2
		if reserve > walkFDParentReserveCap {
			reserve = walkFDParentReserveCap
		}
		walkFDPrefetchLimit = walkFDBudget - reserve
	})
}

func canLendWalkDirFD() bool {
	return openWalkDirFDs.Load() < walkFDPrefetchLimit
}

// dirFDHandle wraps an open directory FD shared across child opens and
// background file prefetchers. It closes automatically when refs reaches 0.
type dirFDHandle struct {
	fd   int
	refs atomic.Int32
}

func (h *dirFDHandle) acquire() {
	if h != nil {
		h.refs.Add(1)
	}
}

func (h *dirFDHandle) release() {
	if h != nil && h.refs.Add(-1) == 0 {
		syscall.Close(h.fd)
		openWalkDirFDs.Add(-1)
	}
}

var (
	direntBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 32768)
			return &b
		},
	}
	buildFileBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 32768)
			return &b
		},
	}
)

type fastDirEntry struct {
	name string
	typ  fs.FileMode
	dir  string
}

func (e fastDirEntry) Name() string      { return e.name }
func (e fastDirEntry) IsDir() bool       { return e.typ.IsDir() }
func (e fastDirEntry) Type() fs.FileMode { return e.typ }
func (e fastDirEntry) Info() (fs.FileInfo, error) {
	return os.Lstat(filepath.Join(e.dir, e.name))
}

func direntTypeToMode(dtyp uint8, dir, name string) fs.FileMode {
	switch dtyp {
	case syscall.DT_REG:
		return 0
	case syscall.DT_DIR:
		return fs.ModeDir
	case syscall.DT_LNK:
		return fs.ModeSymlink
	case syscall.DT_FIFO:
		return fs.ModeNamedPipe
	case syscall.DT_SOCK:
		return fs.ModeSocket
	case syscall.DT_BLK:
		return fs.ModeDevice
	case syscall.DT_CHR:
		return fs.ModeDevice | fs.ModeCharDevice
	default:
		if fi, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return fi.Mode().Type()
		}
		return 0
	}
}

func readDirFD(fd int, dir string) ([]fs.DirEntry, error) {
	bufPtr := direntBufPool.Get().(*[]byte)
	buf := *bufPtr
	defer direntBufPool.Put(bufPtr)

	var entries []fs.DirEntry
	for {
		n, err := syscall.ReadDirent(fd, buf)
		for err == syscall.EINTR {
			n, err = syscall.ReadDirent(fd, buf)
		}
		if err != nil {
			return nil, &os.PathError{Op: "readdirent", Path: dir, Err: err}
		}
		if n <= 0 {
			break
		}
		for pos := 0; pos < n; {
			d := (*syscall.Dirent)(unsafe.Pointer(&buf[pos]))
			reclen := int(d.Reclen)
			if reclen == 0 {
				break
			}
			pos += reclen
			if d.Ino == 0 {
				continue
			}
			namePtr := (*[256]byte)(unsafe.Pointer(&d.Name[0]))
			nlen := 0
			for nlen < len(namePtr) && namePtr[nlen] != 0 {
				nlen++
			}
			if nlen == 1 && namePtr[0] == '.' {
				continue
			}
			if nlen == 2 && namePtr[0] == '.' && namePtr[1] == '.' {
				continue
			}
			name := string(namePtr[:nlen])
			entries = append(entries, fastDirEntry{
				name: name,
				typ:  direntTypeToMode(d.Type, dir, name),
				dir:  dir,
			})
		}
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int {
		if a.Name() < b.Name() {
			return -1
		}
		if a.Name() > b.Name() {
			return 1
		}
		return 0
	})
	return entries, nil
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
	closeFD := true
	defer func() {
		if closeFD {
			syscall.Close(dfd)
		}
	}()

	entries, dirErr := readDirFD(dfd, dir)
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
			h := &dirFDHandle{fd: dfd}
			h.refs.Store(1)
			closeFD = false
			return entries, bf, h, dirErr, bfErr
		}
		openWalkDirFDs.Add(-1)
	}
	return entries, bf, nil, dirErr, bfErr
}
