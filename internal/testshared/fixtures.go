// Copyright (c) 2025 Andre Jacobs
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package testshared

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// FixtureBaseTime is the modification time given to every fixture file and
// directory unless a test case needs it to be different.
var FixtureBaseTime = time.Date(2023, 10, 31, 5, 30, 42, 0, time.UTC)

// CopyTree copies the file hierarchy at src to dst, keeping the permission
// bits. Modification times are NOT preserved; use SetTreeModTime afterwards.
func CopyTree(src string, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)

		info, err := d.Info()
		if err != nil {
			return err
		}

		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		}

		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported fixture file type %v: %q", info.Mode().Type(), p)
		}

		in, err := os.Open(p) //nolint:gosec // G122: test fixtures copied from the repository
		if err != nil {
			return err
		}
		defer in.Close()

		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}

		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		// Honour the exact permission bits regardless of the umask.
		return os.Chmod(target, info.Mode().Perm())
	})
}

// SetTreeModTime sets the access and modification time of every entry in the
// hierarchy (including root itself) to t.
func SetTreeModTime(root string, t time.Time) error {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Directories are touched last (deepest first) since changing
			// files inside of them is not an issue but being explicit is.
			dirs = append(dirs, p)
			return nil
		}
		return os.Chtimes(p, t, t) //nolint:gosec // G122: test fixtures inside of a temporary directory
	})
	if err != nil {
		return err
	}

	for i := len(dirs) - 1; i >= 0; i-- {
		if err := os.Chtimes(dirs[i], t, t); err != nil {
			return err
		}
	}
	return nil
}

// DiffFixtures creates a copy of internal/testdata/diff inside of dir with
// deterministic modification times and permissions, so that the diff tests do
// not depend on when (or how) the git repository was checked out.
//
// testdataDir is the (relative) path to internal/testdata from the test.
//
// Expected differences between a and b:
//   - both/6.txt has a different size
//   - both/7.txt has different permissions (read-only on b, which unlike the
//     executable bit also exists on Windows)
//   - both/8.txt has a different modification time
//
// c and d only differ in the content of changed.txt (same size and time).
func DiffFixtures(testdataDir string, dir string) (string, error) {
	root := filepath.Join(dir, "diff")
	if err := CopyTree(filepath.Join(testdataDir, "diff"), root); err != nil {
		return "", err
	}

	for _, p := range []string{"a/both/7.txt", "b/both/7.txt"} {
		if err := os.Chmod(filepath.Join(root, p), 0o644); err != nil {
			return "", err
		}
	}
	if err := os.Chmod(filepath.Join(root, "b/both/7.txt"), 0o444); err != nil {
		return "", err
	}

	if err := SetTreeModTime(root, FixtureBaseTime); err != nil {
		return "", err
	}

	changedTime := time.Date(2023, 11, 12, 6, 33, 24, 0, time.UTC)
	// The root directories differ in content and thus also in modification time.
	if err := os.Chtimes(filepath.Join(root, "b"), changedTime, changedTime); err != nil {
		return "", err
	}
	if err := os.Chtimes(filepath.Join(root, "b/both/8.txt"), changedTime, changedTime); err != nil {
		return "", err
	}

	return root, nil
}
