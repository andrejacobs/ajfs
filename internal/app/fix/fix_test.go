// Copyright (c) 2026 Andre Jacobs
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

package fix_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/ajfs/internal/app/fix"
	"github.com/andrejacobs/ajfs/internal/app/scan"
	"github.com/andrejacobs/ajfs/internal/db"
	"github.com/andrejacobs/go-aj/ajhash"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Size of the prefix header (signature + version) and of the header that follows it.
const (
	prefixHeaderSize = 4 + 2
	headerSize       = 5*4 + 2 + 2*4 + 8*4
)

func createDatabase(t *testing.T) string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "unit-testing.ajfs")
	require.NoError(t, scan.Run(scan.Config{
		CommonConfig: config.CommonConfig{
			DbPath: dbPath,
			Stdout: io.Discard,
			Stderr: io.Discard,
		},
		Root:            "../../testdata/scan",
		CalculateHashes: true,
		Algo:            ajhash.AlgoSHA1,
	}))
	return dbPath
}

// zeroHeader damages the database by overwriting the header with zeros.
func zeroHeader(t *testing.T, dbPath string) {
	t.Helper()
	f, err := os.OpenFile(dbPath, os.O_RDWR, 0)
	require.NoError(t, err)
	_, err = f.WriteAt(make([]byte, headerSize), prefixHeaderSize)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

func newConfig(dbPath string, stdin string, out *bytes.Buffer) fix.Config {
	return fix.Config{
		CommonConfig: config.CommonConfig{
			DbPath: dbPath,
			Stdout: out,
			Stderr: out,
		},
		Stdin: strings.NewReader(stdin),
	}
}

func TestFixNeedsConfirmation(t *testing.T) {
	dbPath := createDatabase(t)
	zeroHeader(t, dbPath)
	before, err := os.ReadFile(dbPath)
	require.NoError(t, err)

	var out bytes.Buffer
	err = fix.Run(newConfig(dbPath, "no\n", &out))
	require.ErrorContains(t, err, "user cancelled")

	after, err := os.ReadFile(dbPath)
	require.NoError(t, err)
	assert.Equal(t, before, after, "nothing may be changed without confirmation")
}

func TestFixDryRun(t *testing.T) {
	dbPath := createDatabase(t)

	var out bytes.Buffer
	cfg := newConfig(dbPath, "", &out)
	cfg.DryRun = true
	require.NoError(t, fix.Run(cfg))
	assert.Contains(t, out.String(), "Nothing to be fixed")

	zeroHeader(t, dbPath)
	out.Reset()
	require.ErrorContains(t, fix.Run(cfg), "database needs to be fixed")
	assert.Contains(t, out.String(), ">> Entries count is expected to be")
}

func TestFixRepairsAndRestores(t *testing.T) {
	dbPath := createDatabase(t)
	t.Chdir(t.TempDir()) // the header backup is written to the current directory
	original, err := os.ReadFile(dbPath)
	require.NoError(t, err)

	zeroHeader(t, dbPath)
	damaged, err := os.ReadFile(dbPath)
	require.NoError(t, err)

	// Fix
	var out bytes.Buffer
	require.NoError(t, fix.Run(newConfig(dbPath, "yes\n", &out)))

	fixed, err := os.ReadFile(dbPath)
	require.NoError(t, err)
	assert.Equal(t, original, fixed)

	dbf, err := db.OpenDatabase(dbPath)
	require.NoError(t, err)
	require.NoError(t, dbf.VerifyChecksums())
	require.NoError(t, dbf.Close())

	// Restore the (damaged) header from the backup
	bakPath := filepath.Base(dbPath) + ".bak"
	require.FileExists(t, bakPath)

	cfg := newConfig(dbPath, "yes\n", &out)
	cfg.RestorePath = bakPath
	require.NoError(t, fix.Run(cfg))

	restored, err := os.ReadFile(dbPath)
	require.NoError(t, err)
	assert.Equal(t, damaged, restored)
}
