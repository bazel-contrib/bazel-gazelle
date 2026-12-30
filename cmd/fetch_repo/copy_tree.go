/* Copyright 2019 The Bazel Authors. All rights reserved.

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

package main

import (
	"io"
	"os"
	"path/filepath"
)

func copyTree(destRoot, srcRoot string) error {
	return copyTreeWithMode(destRoot, srcRoot, 0)
}

func copyTreeWithMode(destRoot, srcRoot string, cloneMode os.FileMode) error {
	return filepath.Walk(srcRoot, func(src string, info os.FileInfo, e error) (err error) {
		if e != nil {
			return e
		}
		rel, err := filepath.Rel(srcRoot, src)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		dest := filepath.Join(destRoot, rel)
		switch {
		case info.Mode().IsDir():
			err = os.Mkdir(dest, 0o777)
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(src)
			if err != nil {
				return err
			}
			err = os.Symlink(target, dest)
			if err != nil {
				return err
			}
		case info.Mode().IsRegular():
			err = copyFile(dest, src, info, cloneMode)
		}
		return err
	})
}

var cloneFile = platformCloneFile

func copyFile(dest, src string, info os.FileInfo, cloneMode os.FileMode) (err error) {
	if cloneMode != 0 && cloneFile(src, dest, info) == nil {
		// Match newly created files regardless of module-cache permissions.
		return os.Chmod(dest, cloneMode)
	}
	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := w.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()
	_, err = io.Copy(w, r)
	return err
}
