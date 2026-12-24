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

// Package update provides the functionality for ajfs update command.
package update

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/ajfs/internal/app/resume"
	"github.com/andrejacobs/ajfs/internal/app/scan"
	"github.com/andrejacobs/ajfs/internal/db"
	"github.com/andrejacobs/ajfs/internal/path"
	"github.com/andrejacobs/go-aj/file"
)

// Config for the ajfs update command.
type Config struct {
	config.CommonConfig
	config.FilterConfig

	KeepCopyPath string // Path to where a copy of the existing database should be kept

	Strict bool // Fail on the first path that can't be read, instead of skipping it.
}

// Process the ajfs update command.
func Run(cfg Config) error {
	cfg.VerbosePrintln(fmt.Sprintf("Updating database file at %q", cfg.DbPath))

	if cfg.KeepCopyPath != "" {
		var err error
		cfg.KeepCopyPath, err = file.ExpandPath(cfg.KeepCopyPath)
		if err != nil {
			return fmt.Errorf("failed to expand path %q. %w", cfg.KeepCopyPath, err)
		}

		cfg.VerbosePrintln(fmt.Sprintf("creating a copy at: %q", cfg.KeepCopyPath))
		_, err = file.CopyFile(context.Background(), cfg.DbPath, cfg.KeepCopyPath)
		if err != nil {
			return fmt.Errorf("failed to create a copy of the database file %q to %q. %w", cfg.DbPath, cfg.KeepCopyPath, err)
		}
	}

	// Rename existing file
	backupDbPath := cfg.DbPath + ".bak"
	cfg.VerbosePrintln(fmt.Sprintf("Backing up current database to: %q", backupDbPath))
	if err := os.Rename(cfg.DbPath, backupDbPath); err != nil {
		return fmt.Errorf("failed to backup database file %q to %q. %w", cfg.DbPath, backupDbPath, err)
	}

	var newDbf *db.DatabaseFile

	// Called when an error happened and we need to restore the backup
	errFn := func(rcvErr error) error {
		cfg.Errorln(rcvErr)

		if newDbf != nil {
			_ = newDbf.Interrupted()
		}

		if err := os.Rename(backupDbPath, cfg.DbPath); err != nil {
			return fmt.Errorf("failed to restore the backup file with error (%w). original error: %w", err, rcvErr)
		}
		return rcvErr
	}

	// Perform new scan
	oldDbf, err := db.OpenDatabase(backupDbPath)
	if err != nil {
		return errFn(err)
	}
	defer oldDbf.Close()

	scanCfg := scan.Config{
		CommonConfig: cfg.CommonConfig,
		FilterConfig: cfg.FilterConfig,
		Root:         oldDbf.RootPath(),
		InitOnly:     true,
		Strict:       cfg.Strict,
	}

	if oldDbf.Features().HasHashTable() {
		scanCfg.CalculateHashes = true
		scanCfg.Algo, err = oldDbf.HashTableAlgo()
		if err != nil {
			return errFn(err)
		}
	}

	// Errors wrapping config.ErrPartial (e.g. unreadable paths that were skipped)
	// still produced a valid database and are reported at the end.
	var partialErrs []error

	if err = scan.Run(scanCfg); err != nil {
		if !errors.Is(err, config.ErrPartial) {
			return errFn(err)
		}
		partialErrs = append(partialErrs, err)
	}

	// Copy existing hashes over for matching entries
	if oldDbf.Features().HasHashTable() {
		newDbf, err = db.ResumeDatabase(cfg.DbPath)
		if err != nil {
			return errFn(err)
		}

		err = oldDbf.ReadAllEntriesWithHashes(func(idx int, pi path.Info, hash []byte) error {
			v, err := newDbf.FindEntryIndexAndOffset(pi.Id)
			if err != nil {
				if !errors.Is(err, db.ErrNotFound) {
					return err
				}
				// Entry no longer exists in new database
				return nil
			}

			// Only keep the hash when the file looks unchanged. Otherwise leave the
			// zero hash in place so that resume will calculate it again.
			newPi, err := newDbf.ReadEntryAtIndex(int(v.Index))
			if err != nil {
				return err
			}
			if !unchangedFile(&pi, &newPi) {
				return nil
			}

			return newDbf.WriteHashEntry(int(v.Index), hash)
		})
		if err != nil {
			return errFn(err)
		}

		if err = newDbf.Close(); err != nil {
			return errFn(err)
		}

		// Start hashing new entries
		resumeCfg := resume.Config{
			CommonConfig: cfg.CommonConfig,
		}
		if err = resume.Run(resumeCfg); err != nil {
			if !errors.Is(err, config.ErrPartial) {
				// Only state in which we will keep the backup and new one
				return err
			}
			partialErrs = append(partialErrs, err)
		}
	}

	// Delete the back up (it needs to be closed first on Windows)
	if err = oldDbf.Close(); err != nil {
		return err
	}
	if err = os.Remove(backupDbPath); err != nil {
		return err
	}

	return errors.Join(partialErrs...)
}

// unchangedFile reports whether the new entry is still the same regular file
// as the old entry, judging by its size and modification time. Permission
// changes do not change the content and thus do not need rehashing.
func unchangedFile(oldPi *path.Info, newPi *path.Info) bool {
	return newPi.IsFile() &&
		(oldPi.Size == newPi.Size) &&
		oldPi.ModTime.Equal(newPi.ModTime)
}
