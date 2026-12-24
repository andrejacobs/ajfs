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

// Package scan provides the functionality for ajfs scan command.
package scan

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/ajfs/internal/app/hashing"
	"github.com/andrejacobs/ajfs/internal/db"
	ajpath "github.com/andrejacobs/ajfs/internal/path"
	"github.com/andrejacobs/ajfs/internal/scanner"
	"github.com/andrejacobs/go-aj/ajhash"
	"github.com/andrejacobs/go-aj/file"
	"github.com/andrejacobs/go-aj/stats"
)

// Config for the ajfs scan command.
type Config struct {
	config.CommonConfig
	config.FilterConfig

	Root string // The path to be scanned.

	ForceOverride bool // Override any existing database file.

	CalculateHashes bool           // Calculate file signature hashes.
	Algo            ajhash.Algo    // Algorithm to use for calculating the hashes.
	hashFn          hashing.HashFn // Hashing function

	DryRun   bool // Only display files and directories that would have been stored in the database.
	InitOnly bool // The initial database will be created without long running processes (hashing).

	// Strict fails the scan on the first path that can't be read. By default
	// such paths are reported, skipped and Run returns an error wrapping
	// [config.ErrPartial] once the database has been written.
	Strict bool

	simulateScanningError      bool // Cause an error while scanning.
	simulateHashingError       bool // Cause an error while calculating file signature hashes.
	simulateInterruptAfterScan bool // Behave as if Ctrl+C was pressed right after the scan finished.
}

// Process the ajfs scan command.
//
// The database is first written to a temporary file next to cfg.DbPath and
// only renamed to cfg.DbPath once it is complete. An existing database (when
// using ForceOverride) is thus only replaced by a complete one, and an
// interrupted or failed scan never leaves a damaged file behind.
func Run(cfg Config) error {
	if cfg.DryRun {
		return dryRun(cfg)
	}

	cfg.VerbosePrintln(fmt.Sprintf("Scanning root path %q", cfg.Root))

	exists, err := file.FileExists(cfg.DbPath)
	if err != nil {
		return fmt.Errorf("failed to create the ajfs database. %w", err)
	}

	if exists && !cfg.ForceOverride {
		return fmt.Errorf("failed to create the ajfs database because a file already exists at %q", cfg.DbPath)
	}

	features := db.FeatureFlags(db.FeatureJustEntries)
	if cfg.CalculateHashes {
		features |= db.FeatureHashTable
		cfg.VerbosePrintln("Will be creating a hash table")
	}

	tempPath, err := TempPathFor(cfg.DbPath)
	if err != nil {
		return err
	}

	cfg.VerbosePrintln(fmt.Sprintf("Creating database file at %q", cfg.DbPath))
	dbf, err := db.CreateDatabase(tempPath, cfg.Root, features)
	if err != nil {
		return err
	}

	committed := false
	defer func() {
		if !committed {
			// Close and remove the incomplete temporary file
			_ = dbf.Interrupted()
			_ = os.Remove(tempPath)
		}
	}()

	signalCtx, stop := config.InterruptContext()
	defer stop()
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()

	// Perform the scan
	skipped := 0
	s := scanner.NewScanner()
	s.FileIncluder = cfg.FileIncluder
	s.DirIncluder = cfg.DirIncluder
	s.FileExcluder = cfg.FileExcluder
	s.DirExcluder = cfg.DirExcluder
	s.Strict = cfg.Strict
	// Never index the database itself (or its update backup) when it is inside of the root path
	s.ExcludeFiles = []string{tempPath, cfg.DbPath, cfg.DbPath + ".bak"}
	s.OnSkip = func(p string, err error) {
		skipped++
		cfg.Errorln(fmt.Sprintf("skipping %q. %v", p, err))
	}

	cfg.ProgressPrintln("Scanning ...")
	startTime := time.Now()
	if err = s.Scan(ctx, dbf); err != nil {
		if ctx.Err() != nil {
			cfg.Errorln("\nApp was interrupted and the ajfs database file is incomplete. File will be deleted.")
		}
		return err
	}
	if cfg.Verbose {
		stats.PrintTimeTaken(cfg.Stdout, "scanning", startTime, time.Now())
	}

	if cfg.simulateInterruptAfterScan {
		cancel()
	}

	// From here on the database is valid. Errors while hashing leave entries
	// with a zero hash that can be completed later with resume.
	var hashErr error
	var hashResult hashing.Result

	if cfg.simulateScanningError {
		hashErr = fmt.Errorf("simulating an error while scanning")
	}

	if cfg.CalculateHashes {
		// The hash table is always written when it was asked for (even when
		// interrupted) so that the database is complete and resumable.
		cfg.VerbosePrintln("Creating initial hash table ...")
		if err := dbf.StartHashTable(cfg.Algo); err != nil {
			return err
		}
		if err := dbf.FinishHashTable(); err != nil {
			return err
		}

		switch {
		case hashErr != nil:
			// simulated scanning error
		case cfg.simulateHashingError:
			hashErr = fmt.Errorf("simulating an error while calculating file signature hashes")
		case cfg.InitOnly:
			cfg.VerbosePrintln("Skipping calculation because of InitOnly")
		case ctx.Err() != nil:
			// interrupted, handled below
		default:
			hashErr = calculateHashes(ctx, cfg, dbf, &hashResult)
		}
	}

	if err := dbf.Close(); err != nil {
		return err
	}

	if err := os.Rename(tempPath, cfg.DbPath); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("failed to move the database from %q to %q. %w", tempPath, cfg.DbPath, err)
	}
	committed = true

	interrupted := (ctx.Err() != nil) || errors.Is(hashErr, context.Canceled)
	if interrupted {
		cfg.Errorln("\nApp was interrupted, however the ajfs database file is still valid.")
		if cfg.CalculateHashes {
			cfg.Errorln("Use 'ajfs resume' to finish calculating the file signature hashes.")
			return fmt.Errorf("%w: interrupted before all the file signature hashes were calculated", config.ErrPartial)
		}
		return nil
	}

	if hashErr != nil {
		return hashErr
	}

	var partial []error
	if skipped > 0 {
		partial = append(partial, fmt.Errorf("%w: skipped %d path(s) that could not be read", config.ErrPartial, skipped))
	}
	if err := hashResult.PartialError(); err != nil {
		partial = append(partial, err)
	}
	if len(partial) > 0 {
		return errors.Join(partial...)
	}

	cfg.VerbosePrintln("Done!")

	return nil
}

func calculateHashes(ctx context.Context, cfg Config, dbf *db.DatabaseFile, result *hashing.Result) error {
	if cfg.Verbose {
		defer stats.MeasureElapsedTime(cfg.Stdout, "calculating file signatures", time.Now())
	}

	var err error
	*result, err = hashing.Run(ctx, cfg.CommonConfig, dbf, cfg.hashFn)
	return err
}

// TempPathFor returns a unique, not yet existing, path in the same directory
// as path. It is used to write a database before atomically renaming it.
func TempPathFor(path string) (string, error) {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s.tmp-%s", path, hex.EncodeToString(buf[:])), nil
}

func dryRun(cfg Config) error {
	cfg.VerbosePrintln(fmt.Sprintf("[DRY-RUN] Scan root path %q", cfg.Root))

	w := file.NewWalker()
	w.DirIncluder = cfg.DirIncluder
	w.FileIncluder = cfg.FileIncluder
	w.FileExcluder = cfg.FileExcluder
	w.DirExcluder = cfg.DirExcluder

	skipped := 0

	fn := func(rcvPath string, d fs.DirEntry, rcvErr error) error {
		if rcvErr != nil {
			// d is nil when the root itself could not be read
			if cfg.Strict || (d == nil) {
				return rcvErr
			}
			skipped++
			cfg.Errorln(fmt.Sprintf("skipping %q. %v", rcvPath, rcvErr))
			if (d != nil) && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		relPath, err := filepath.Rel(cfg.Root, rcvPath)
		if err != nil {
			return err
		}

		// Display the path the way it would be stored in the database
		cfg.Println(ajpath.FromOS(relPath))

		return nil
	}

	if err := w.Walk(cfg.Root, fn); err != nil {
		return fmt.Errorf("failed to scan %q. %w", cfg.Root, err)
	}

	if skipped > 0 {
		return fmt.Errorf("%w: skipped %d path(s) that could not be read", config.ErrPartial, skipped)
	}

	return nil
}
