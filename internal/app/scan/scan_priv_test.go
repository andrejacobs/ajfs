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

package scan

import (
	"bytes"
	"context"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/ajfs/internal/app/resume"
	"github.com/andrejacobs/ajfs/internal/db"
	"github.com/andrejacobs/ajfs/internal/path"
	"github.com/andrejacobs/ajfs/internal/testshared"
	"github.com/andrejacobs/go-aj/ajhash"
	"github.com/andrejacobs/go-aj/file"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScanWithErrors(t *testing.T) {
	tempFile := filepath.Join(t.TempDir(), "unit-testing")
	_ = os.Remove(tempFile)
	defer os.Remove(tempFile)

	cfg := initialConfig()
	cfg.DbPath = tempFile
	cfg.CalculateHashes = true
	cfg.Algo = ajhash.AlgoSHA1

	// Cause an error while scanning
	cfg.simulateScanningError = true

	var err error
	require.NotPanics(t, func() {
		err = Run(cfg)
	})

	require.ErrorContains(t, err, "simulating an error while scanning")
}

func TestScanWithHashingErrors(t *testing.T) {
	tempFile := filepath.Join(t.TempDir(), "unit-testing")
	_ = os.Remove(tempFile)
	defer os.Remove(tempFile)

	cfg := initialConfig()
	cfg.DbPath = tempFile
	cfg.CalculateHashes = true
	cfg.Algo = ajhash.AlgoSHA1

	// Cause an error while hashing
	cfg.simulateHashingError = true

	err := Run(cfg)
	require.Error(t, err)

	// Validate: Expect the database to still be valid
	paths, err := testshared.DatabasePaths(cfg.DbPath)
	require.NoError(t, err)

	expPaths, err := testshared.ExpectedPaths(cfg.Root, nil)
	require.NoError(t, err)

	assert.ElementsMatch(t, expPaths, paths)
}

func TestScanWithHashingErrorsShouldBeAbleToContinue(t *testing.T) {
	tempFile := filepath.Join(t.TempDir(), "unit-testing")
	_ = os.Remove(tempFile)
	defer os.Remove(tempFile)

	cfg := initialConfig()
	cfg.DbPath = tempFile
	cfg.CalculateHashes = true
	cfg.Algo = ajhash.AlgoSHA1

	// Cause an error while hashing
	const expErrMsg = "simulating a file hashing that failed"
	count := 0
	cfg.hashFn = func(ctx context.Context, path string, hasher hash.Hash, w io.Writer) ([]byte, uint64, error) {
		count++
		if count == 3 || count == 7 {
			return nil, 0, errors.New(expErrMsg)
		}
		return file.Hash(ctx, path, hasher, w)
	}

	var errOutput bytes.Buffer
	cfg.Stderr = &errOutput

	err := Run(cfg)
	// Completed, but with files that could not be hashed
	require.ErrorIs(t, err, config.ErrPartial)
	require.ErrorContains(t, err, "failed to calculate the hash for 2 file(s)")

	require.Contains(t, errOutput.String(), expErrMsg)

	// Validate: Expect the database to still be valid
	paths, err := testshared.DatabasePaths(cfg.DbPath)
	require.NoError(t, err)

	expPaths, err := testshared.ExpectedPaths(cfg.Root, nil)
	require.NoError(t, err)

	assert.ElementsMatch(t, expPaths, paths)

	// Count incomplete hashes
	dbf, err := db.OpenDatabase(cfg.DbPath)
	require.NoError(t, err)

	count = 0
	err = dbf.ReadHashTableEntries(func(idx int, hash []byte) error {
		if ajhash.AllZeroBytes(hash) {
			count++
		}
		return nil
	})
	require.NoError(t, dbf.Close())
	require.NoError(t, err)
	require.Equal(t, 2, count)

	// Resume
	cfg.Stderr = io.Discard
	err = resume.Run(resume.Config{CommonConfig: cfg.CommonConfig})
	require.NoError(t, err)

	dbf, err = db.OpenDatabase(cfg.DbPath)
	require.NoError(t, err)
	defer dbf.Close()

	count = 0
	err = dbf.EntriesNeedHashing(func(idx int, pi path.Info) error {
		count++
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 0, count)
}

func initialConfig() Config {
	cfg := Config{
		CommonConfig: config.CommonConfig{
			Stdout: io.Discard,
			Stderr: io.Discard,
		},
		Root: "../../testdata/scan",
	}
	return cfg
}

// Regression test: pressing Ctrl+C after the scan finished but before hashing
// started used to panic ("not all the expected features were created").
func TestScanInterruptedBeforeHashing(t *testing.T) {
	cfg := initialConfig()
	cfg.DbPath = filepath.Join(t.TempDir(), "unit-testing")
	cfg.CalculateHashes = true
	cfg.Algo = ajhash.AlgoSHA1
	cfg.simulateInterruptAfterScan = true

	var err error
	require.NotPanics(t, func() {
		err = Run(cfg)
	})
	require.ErrorIs(t, err, config.ErrPartial)

	// The database is valid and every file still needs to be hashed
	dbf, err := db.OpenDatabase(cfg.DbPath)
	require.NoError(t, err)
	require.NoError(t, dbf.VerifyChecksums())
	count := 0
	require.NoError(t, dbf.EntriesNeedHashing(func(idx int, pi path.Info) error {
		count++
		return nil
	}))
	require.NoError(t, dbf.Close())
	assert.Equal(t, dbf.FileEntriesCount(), count)
	assert.Positive(t, count)

	// And resume can finish the job
	require.NoError(t, resume.Run(resume.Config{CommonConfig: cfg.CommonConfig}))
}

// No temporary files may be left behind, not even when the scan fails.
func TestScanLeavesNoTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := initialConfig()
	cfg.DbPath = filepath.Join(dir, "unit-testing")
	cfg.CalculateHashes = true
	cfg.Algo = ajhash.AlgoSHA1
	require.NoError(t, Run(cfg))

	cfg.DbPath = filepath.Join(dir, "failed")
	cfg.Root = filepath.Join(dir, "does-not-exist")
	require.Error(t, Run(cfg))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.Equal(t, []string{"unit-testing"}, names)
}
