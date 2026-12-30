//go:build linux

package walk_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/bazel-contrib/bazel-gazelle/v2/walk"
)

func TestCanceledWalksShareReadBudget(t *testing.T) {
	if os.Getenv("GAZELLE_TEST_CANCELED_WALKS") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCanceledWalksShareReadBudget$")
		cmd.Env = append(os.Environ(), "GAZELLE_TEST_CANCELED_WALKS=1", "GOMAXPROCS=4")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("low-descriptor subprocess: %v\n%s", err, output)
		}
		return
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	if limit.Max < 64 {
		t.Skip("descriptor hard limit is below 64")
	}
	limit.Cur = 64
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "000_empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	var content strings.Builder
	for i := range 256 {
		fmt.Fprintf(&content, "filegroup(name = %q, srcs = [\"file.txt\"])\n", fmt.Sprint(i))
	}
	for i := range 192 {
		lib := filepath.Join(dir, fmt.Sprintf("p%04d", i), "lib")
		if err := os.MkdirAll(lib, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lib, "BUILD.bazel"), []byte(content.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for trial := range 3 {
		for range 5 {
			ctx, cancel := context.WithCancel(t.Context())
			c, exts := testConfig(t, dir)
			err := walk.Walk(ctx, c, exts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
				cancel()
				return walk.WalkFuncResult{}, nil
			})
			cancel()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled walk: %v", err)
			}
		}
		c, exts := testConfig(t, dir)
		updated := 0
		err := walk.Walk(t.Context(), c, exts, walk.NewCache(c), []string{dir}, walk.VisitAllUpdateSubdirsMode, func(args walk.WalkFuncArgs) (walk.WalkFuncResult, error) {
			if args.Update {
				updated++
			}
			return walk.WalkFuncResult{}, nil
		})
		if err != nil || updated != 386 {
			t.Fatalf("trial %d: updated %d directories, want 386; error: %v", trial, updated, err)
		}
	}
}
