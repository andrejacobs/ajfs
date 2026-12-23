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

// Package hashing calculates the file signature hashes for the entries in a
// database that still need them. It is shared by scan, resume and update.
package hashing

import (
	"context"
	"errors"
	"fmt"
	"hash"
	"io"
	"path/filepath"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/ajfs/internal/db"
	"github.com/andrejacobs/ajfs/internal/path"
	"github.com/andrejacobs/go-aj/file"
	"github.com/andrejacobs/go-aj/human"
	"github.com/schollz/progressbar/v3"
)

// HashFn calculates the hash of the file at path. The bytes read are also
// written to w when it is not nil.
type HashFn func(ctx context.Context, path string, hasher hash.Hash, w io.Writer) ([]byte, uint64, error)

// Result describes the outcome of Run.
type Result struct {
	Hashed int // Number of files that were hashed.
	Failed int // Number of files that could not be hashed (they keep the zero hash).
}

// Run calculates the hash of every file entry that does not have one yet and
// writes it to the database. The database must have been created or resumed
// for writing and must contain a hash table.
//
// Files that can't be hashed are reported to cfg.Stderr and skipped, they can
// be retried later with resume. If ctx is cancelled, Run stops and returns an
// error that wraps context.Canceled; everything hashed so far is kept.
func Run(ctx context.Context, cfg config.CommonConfig, dbf *db.DatabaseFile, hashFn HashFn) (Result, error) {
	if hashFn == nil {
		hashFn = file.Hash
	}

	var result Result

	algo, err := dbf.HashTableAlgo()
	if err != nil {
		return result, err
	}

	cfg.VerbosePrintln("Calculating file signature hashes ...")
	cfg.VerbosePrintln(fmt.Sprintf("  Algorithm: %s", algo))

	var progress *progressbar.ProgressBar
	count := uint64(0)
	totalCount := uint64(0)

	if cfg.Progress {
		cfg.ProgressPrintln("Calculating progress information ...")
		stats, err := dbf.CalculateStats()
		if err != nil {
			return result, err
		}
		totalCount = stats.FileCount

		todoSize := uint64(0)
		todoCount := uint64(0)
		err = dbf.EntriesNeedHashing(func(idx int, pi path.Info) error {
			todoSize += pi.Size
			todoCount++
			return nil
		})
		if err != nil {
			return result, err
		}

		if todoCount != totalCount {
			cfg.VerbosePrintln(fmt.Sprintf("Still need to process %d files [%s]", todoCount, human.Bytes(todoSize)))
		}

		progress = progressbar.DefaultBytes(int64(stats.TotalFileSize))              //nolint:gosec // disable G115
		if err = progress.Set64(int64(stats.TotalFileSize - todoSize)); err != nil { //nolint:gosec // disable G115
			return result, err
		}
		count = totalCount - todoCount
	}

	// Only pass a non-nil io.Writer when there is a progress bar. A typed nil
	// *ProgressBar inside of an io.Writer is not a nil interface.
	var progressWriter io.Writer
	if progress != nil {
		progressWriter = progress
	}

	err = dbf.EntriesNeedHashing(func(idx int, pi path.Info) error {
		if progress != nil {
			progress.Describe(fmt.Sprintf("[%d/%d]", count+1, totalCount))
		} else {
			cfg.VerbosePrintln(fmt.Sprintf("Hashing %q", pi.Path))
		}
		count++

		fullPath := filepath.Join(dbf.RootPath(), pi.Path)
		hash, read, err := hashFn(ctx, fullPath, algo.Hasher(), progressWriter)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}

			// Keep the progress bar in step with the total
			if (progress != nil) && (pi.Size > read) {
				_ = progress.Add64(int64(pi.Size - read)) //nolint:gosec // disable G115
			}

			result.Failed++
			if progress != nil {
				// Don't clobber the progress bar's line
				fmt.Fprintln(cfg.Stderr)
			}
			fmt.Fprintf(cfg.Stderr, "failed to calculate the hash for %q. %v\n", fullPath, err)
			return nil
		}

		if len(hash) != algo.Size() {
			return fmt.Errorf("unexpected hash size %d for %q, expected %d", len(hash), fullPath, algo.Size())
		}

		if err = dbf.WriteHashEntry(idx, hash); err != nil {
			return fmt.Errorf("failed to write the hash for %q. %w", fullPath, err)
		}
		result.Hashed++
		return nil
	})

	if progress != nil {
		_ = progress.Finish()
		cfg.Println()
	}

	if err != nil {
		return result, err
	}

	return result, nil
}

// PartialError returns an error wrapping config.ErrPartial when some files
// failed to be hashed, otherwise nil.
func (r Result) PartialError() error {
	if r.Failed == 0 {
		return nil
	}
	return fmt.Errorf("%w: failed to calculate the hash for %d file(s), run 'ajfs resume' to try again", config.ErrPartial, r.Failed)
}
