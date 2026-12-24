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

// Package scanner is responsible for walking a file hierarchy and writing to an ajfs database.
package scanner

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/andrejacobs/ajfs/internal/db"
	"github.com/andrejacobs/ajfs/internal/path"
	"github.com/andrejacobs/go-aj/file"
)

// Scanner is used to walk a file hierarchy, perform filtering and then to write to an ajfs database.
type Scanner struct {
	DirIncluder  file.MatchPathFn // Determine which directories should be walked
	FileIncluder file.MatchPathFn // Determine which files should be walked

	DirExcluder  file.MatchPathFn // Determine which directories should not be walked
	FileExcluder file.MatchPathFn // Determine which files should not be walked

	// Files that must never be stored, e.g. the database that is being
	// written to when it lives inside of the hierarchy being scanned.
	// Files are compared using os.SameFile and paths that don't exist are ignored.
	ExcludeFiles []string

	// Strict makes the scan fail on the first path that can't be read.
	// By default such paths are reported to OnSkip and skipped.
	Strict bool

	// OnSkip is called for every path that is skipped because it could not be
	// read (only when Strict is false).
	OnSkip func(path string, err error)
}

// Create a new scanner.
func NewScanner() Scanner {
	fileExcluder := DefaultFileExcluder()
	return Scanner{
		DirIncluder:  file.MatchAlways,
		FileIncluder: file.MatchAlways,
		DirExcluder:  file.MatchNever,
		FileExcluder: fileExcluder,
	}
}

// Return the default file excluder.
func DefaultFileExcluder() file.MatchPathFn {
	if runtime.GOOS == "darwin" {
		return file.MatchAppleProtected(file.MatchAppleDSStore(file.MatchNever))
	}

	return file.MatchAppleDSStore(file.MatchNever)
}

// Scan starts the file hierarchy traversal and will write the found path info objects to the database.
// dbf should be a newly created database [db.CreateDatabase].
func (s Scanner) Scan(ctx context.Context, dbf *db.DatabaseFile) error {
	if s.FileExcluder == nil {
		s.FileExcluder = DefaultFileExcluder()
	}

	w := file.NewWalker()
	w.DirIncluder = s.DirIncluder
	w.FileIncluder = s.FileIncluder
	w.FileExcluder = s.FileExcluder
	w.DirExcluder = s.DirExcluder

	excluded := excludedFiles(s.ExcludeFiles)
	root := dbf.RootPath()

	fn := func(rcvPath string, d fs.DirEntry, rcvErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		if rcvErr != nil {
			return s.skip(root, rcvPath, d, rcvErr)
		}

		if (len(excluded) > 0) && !d.IsDir() && isExcluded(rcvPath, excluded) {
			return nil
		}

		relPath, err := filepath.Rel(root, rcvPath)
		if err != nil {
			return err
		}

		info, err := path.InfoFromWalk(relPath, d)
		if err != nil {
			// e.g. the file was deleted while scanning
			return s.skip(root, rcvPath, d, err)
		}

		return dbf.WriteEntry(&info)
	}

	if err := w.Walk(root, fn); err != nil {
		return fmt.Errorf("failed to scan %q and create ajfs database %q. %w", root, dbf.Path(), err)
	}

	return dbf.FinishEntries()
}

// skip decides what to do with a path that could not be read.
func (s Scanner) skip(root string, p string, d fs.DirEntry, err error) error {
	// The root itself can't be skipped and strict mode fails on everything.
	// (d is nil when WalkDir could not read the root).
	if s.Strict || (d == nil) || (filepath.Clean(p) == filepath.Clean(root)) {
		return err
	}

	if s.OnSkip != nil {
		s.OnSkip(p, err)
	}

	if (d != nil) && d.IsDir() {
		// WalkDir calls back a second time for a directory it could not read.
		// The directory itself has already been stored at this point.
		return fs.SkipDir
	}
	return nil
}

func excludedFiles(paths []string) []os.FileInfo {
	result := make([]os.FileInfo, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		if fi, err := os.Stat(p); err == nil {
			result = append(result, fi)
		}
	}
	return result
}

func isExcluded(p string, excluded []os.FileInfo) bool {
	base := filepath.Base(p)
	for _, ex := range excluded {
		if ex.Name() != base {
			continue
		}
		if fi, err := os.Stat(p); (err == nil) && os.SameFile(fi, ex) {
			return true
		}
	}
	return false
}
