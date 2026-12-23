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

package scan_test

import (
	"bytes"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/ajfs/internal/app/scan"
	"github.com/andrejacobs/ajfs/internal/db"
	"github.com/andrejacobs/ajfs/internal/path"
	"github.com/andrejacobs/ajfs/internal/testshared"
	"github.com/andrejacobs/go-aj/ajhash"
	"github.com/andrejacobs/go-aj/random"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExistingFile(t *testing.T) {
	tempFile, err := random.CreateTempFile("", "unit-testing", 1)
	require.NoError(t, err)
	defer os.Remove(tempFile)

	cfg := initialConfig()
	cfg.DbPath = tempFile

	err = scan.Run(cfg)
	assert.ErrorContains(t, err, "file already exists at")
}

func TestOverrideExistingFile(t *testing.T) {
	tempFile, err := random.CreateTempFile("", "unit-testing", 1)
	require.NoError(t, err)
	defer os.Remove(tempFile)

	cfg := initialConfig()
	cfg.DbPath = tempFile
	cfg.ForceOverride = true

	err = scan.Run(cfg)
	assert.NoError(t, err)
}

func TestScan(t *testing.T) {
	tempFile := filepath.Join(t.TempDir(), "unit-testing")
	_ = os.Remove(tempFile)
	defer os.Remove(tempFile)

	cfg := initialConfig()
	cfg.DbPath = tempFile

	err := scan.Run(cfg)
	require.NoError(t, err)

	// Validate
	paths, err := testshared.DatabasePaths(cfg.DbPath)
	require.NoError(t, err)

	expPaths, err := testshared.ExpectedPaths(cfg.Root, nil)
	require.NoError(t, err)

	assert.ElementsMatch(t, expPaths, paths)
}

func TestScanEmptyDir(t *testing.T) {
	scanDir, err := os.MkdirTemp("", "test-empty")
	require.NoError(t, err)

	tempFile := filepath.Join(t.TempDir(), "unit-testing")
	_ = os.Remove(tempFile)
	defer os.Remove(tempFile)

	cfg := initialConfig()
	cfg.DbPath = tempFile
	cfg.Root = scanDir

	err = scan.Run(cfg)
	require.NoError(t, err)

	paths, err := testshared.DatabasePaths(cfg.DbPath)
	require.NoError(t, err)
	// Expect the root dir to be in the database and which is relative to itself "."
	require.Len(t, paths, 1)
	assert.Equal(t, ".", paths[0].Path)
}

func TestScanWithHashes(t *testing.T) {
	testCases := []struct {
		algo         ajhash.Algo
		hashDeepFile string
	}{
		{
			algo:         ajhash.AlgoSHA1,
			hashDeepFile: "../../testdata/expected/scan.sha1",
		},
		{
			algo:         ajhash.AlgoSHA256,
			hashDeepFile: "../../testdata/expected/scan.sha256",
		},
		// Can't test SHA-512 atm because hashdeep doesn't support it
	}
	for _, tC := range testCases {
		t.Run(tC.algo.String(), func(t *testing.T) {
			algo := tC.algo

			tempFile := filepath.Join(t.TempDir(), "unit-testing")
			_ = os.Remove(tempFile)
			defer os.Remove(tempFile)

			cfg := initialConfig()
			cfg.DbPath = tempFile
			cfg.CalculateHashes = true
			cfg.Algo = algo

			err := scan.Run(cfg)
			require.NoError(t, err)

			// Validate
			paths, err := testshared.DatabasePaths(cfg.DbPath)
			require.NoError(t, err)

			expPaths, err := testshared.ExpectedPaths(cfg.Root, nil)
			require.NoError(t, err)

			assert.ElementsMatch(t, expPaths, paths)

			expectedHashDeep, err := testshared.ReadHashDeepFile(tC.hashDeepFile)
			require.NoError(t, err)

			// Map from path to hash string
			exp := make(map[string]string, len(expectedHashDeep))
			for _, hd := range expectedHashDeep {
				exp[hd.Path] = hd.Hash
			}

			dbf, err := db.OpenDatabase(cfg.DbPath)
			require.NoError(t, err)
			defer dbf.Close()

			ht, err := dbf.ReadHashTable()
			require.NoError(t, err)

			result := make(map[string]string, len(ht))
			for k, v := range ht {
				pi, err := dbf.ReadEntryAtIndex(k)
				require.NoError(t, err)
				hash := hex.EncodeToString(v)
				result[pi.Path] = hash
			}

			assert.Equal(t, exp, result)
		})

	}
}

func TestScanInitOnly(t *testing.T) {
	testCases := []struct {
		algo ajhash.Algo
	}{
		{
			algo: ajhash.AlgoSHA1,
		},
		{
			algo: ajhash.AlgoSHA256,
		},
		{
			algo: ajhash.AlgoSHA512,
		},
	}
	for _, tC := range testCases {
		t.Run(tC.algo.String(), func(t *testing.T) {
			tempFile := filepath.Join(t.TempDir(), "unit-testing")
			_ = os.Remove(tempFile)
			defer os.Remove(tempFile)

			cfg := initialConfig()
			cfg.DbPath = tempFile
			cfg.CalculateHashes = true
			cfg.Algo = tC.algo
			cfg.InitOnly = true

			err := scan.Run(cfg)
			require.NoError(t, err)

			// Verify
			dbf, err := db.OpenDatabase(tempFile)
			require.NoError(t, err)
			defer dbf.Close()

			require.True(t, dbf.Features().HasHashTable())
			algo, err := dbf.HashTableAlgo()
			require.NoError(t, err)
			assert.Equal(t, tC.algo, algo)

			ht, err := dbf.ReadHashTable()
			require.NoError(t, err)
			assert.Empty(t, ht)
		})
	}
}

func TestScanVerbose(t *testing.T) {
	tempFile := filepath.Join(t.TempDir(), "unit-testing")
	_ = os.Remove(tempFile)
	defer os.Remove(tempFile)

	cfg := initialConfig()

	var out bytes.Buffer
	cfg.Stdout = &out

	cfg.DbPath = tempFile
	cfg.Verbose = true
	cfg.CalculateHashes = true
	cfg.Algo = ajhash.AlgoSHA1

	err := scan.Run(cfg)
	require.NoError(t, err)

	outStr := out.String()
	assert.Contains(t, outStr, "Scanning root path")
	assert.Contains(t, outStr, "Creating database file at")
	assert.Contains(t, outStr, "Scanning ...")
	assert.Contains(t, outStr, "scanning took:")
	assert.Contains(t, outStr, "Calculating file signature hashes ...")
	assert.Contains(t, outStr, "calculating file signatures took:")
	assert.Contains(t, outStr, "Done!")
}

//-----------------------------------------------------------------------------

func initialConfig() scan.Config {
	cfg := scan.Config{
		CommonConfig: config.CommonConfig{
			Stdout: io.Discard,
			Stderr: io.Discard,
		},
		Root: "../../testdata/scan",
	}
	return cfg
}

func dbPathsOf(t *testing.T, dbPath string) []string {
	t.Helper()
	dbf, err := db.OpenDatabase(dbPath)
	require.NoError(t, err)
	defer dbf.Close()

	var result []string
	require.NoError(t, dbf.ReadAllEntries(func(idx int, pi path.Info) error {
		result = append(result, filepath.ToSlash(pi.Path))
		return nil
	}))
	return result
}

// makeUnreadableDir creates root/a.txt, root/locked/secret.txt and root/z.txt
// and removes all permissions from root/locked.
func makeUnreadableDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("permissions can't be removed this way on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "locked"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "locked", "secret.txt"), []byte("s"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "z.txt"), []byte("z"), 0o644))
	require.NoError(t, os.Chmod(filepath.Join(root, "locked"), 0))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "locked"), 0o755) })
	return root
}

func TestScanSkipsUnreadableDirectories(t *testing.T) {
	root := makeUnreadableDir(t)

	var stderr bytes.Buffer
	cfg := scan.Config{
		CommonConfig: config.CommonConfig{
			DbPath: filepath.Join(t.TempDir(), "unit-testing"),
			Stdout: io.Discard,
			Stderr: &stderr,
		},
		Root: root,
	}

	err := scan.Run(cfg)
	require.ErrorIs(t, err, config.ErrPartial)
	assert.ErrorContains(t, err, "skipped 1 path(s)")
	assert.Contains(t, stderr.String(), "locked")

	assert.ElementsMatch(t, []string{".", "a.txt", "locked", "z.txt"}, dbPathsOf(t, cfg.DbPath))
}

func TestScanStrictFailsOnUnreadableDirectories(t *testing.T) {
	root := makeUnreadableDir(t)

	cfg := scan.Config{
		CommonConfig: config.CommonConfig{
			DbPath: filepath.Join(t.TempDir(), "unit-testing"),
			Stdout: io.Discard,
			Stderr: io.Discard,
		},
		Root:   root,
		Strict: true,
	}

	err := scan.Run(cfg)
	require.Error(t, err)
	assert.NotErrorIs(t, err, config.ErrPartial)
	assert.NoFileExists(t, cfg.DbPath)
}

// Regression test: the database being written used to be indexed when it was
// inside of the root path (e.g. "ajfs scan ." with the default ./db.ajfs).
func TestScanExcludesTheDatabaseItself(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644))

	cfg := scan.Config{
		CommonConfig: config.CommonConfig{
			DbPath: filepath.Join(root, "db.ajfs"),
			Stdout: io.Discard,
			Stderr: io.Discard,
		},
		Root:            root,
		CalculateHashes: true,
		Algo:            ajhash.AlgoSHA1,
	}
	require.NoError(t, scan.Run(cfg))
	assert.ElementsMatch(t, []string{".", "a.txt"}, dbPathsOf(t, cfg.DbPath))

	// Scanning again with --force must also not include the existing database
	cfg.ForceOverride = true
	require.NoError(t, scan.Run(cfg))
	assert.ElementsMatch(t, []string{".", "a.txt"}, dbPathsOf(t, cfg.DbPath))
}

// --force used to delete the existing database before the new scan started.
func TestScanForceKeepsExistingDatabaseWhenScanFails(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "unit-testing")
	cfg := scan.Config{
		CommonConfig: config.CommonConfig{
			DbPath: dbPath,
			Stdout: io.Discard,
			Stderr: io.Discard,
		},
		Root: "../../testdata/scan",
	}
	require.NoError(t, scan.Run(cfg))
	before := dbPathsOf(t, dbPath)

	cfg.ForceOverride = true
	cfg.Root = filepath.Join(t.TempDir(), "does-not-exist")
	require.Error(t, scan.Run(cfg))

	assert.Equal(t, before, dbPathsOf(t, dbPath))
}
