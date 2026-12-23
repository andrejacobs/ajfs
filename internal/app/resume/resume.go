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

// Package resume provides the functionality for ajfs resume command.
package resume

import (
	"context"
	"errors"
	"fmt"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/ajfs/internal/app/hashing"
	"github.com/andrejacobs/ajfs/internal/db"
)

// Config for the ajfs resume command.
type Config struct {
	config.CommonConfig

	hashFn hashing.HashFn // Hashing function
}

// Process the ajfs resume command.
//
// Calculates the file signature hashes that are still missing. Files that
// can't be hashed are skipped and Run returns an error wrapping
// [config.ErrPartial] after the database has been saved.
func Run(cfg Config) (err error) {
	cfg.ProgressPrintln(fmt.Sprintf("Resuming database file at %q", cfg.DbPath))
	dbf, err := db.ResumeDatabase(cfg.DbPath)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := dbf.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	if !dbf.Features().HasHashTable() {
		cfg.VerbosePrintln("Nothing to resume")
		return nil
	}

	ctx, stop := config.InterruptContext()
	defer stop()

	result, err := hashing.Run(ctx, cfg.CommonConfig, dbf, cfg.hashFn)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			return err
		}
	}

	if ctx.Err() != nil {
		cfg.Errorln("\nApp was interrupted, however the ajfs database file is still valid.")
		return fmt.Errorf("%w: interrupted before all the file signature hashes were calculated", config.ErrPartial)
	}

	if err := result.PartialError(); err != nil {
		return err
	}

	cfg.VerbosePrintln("Done!")
	return nil
}
