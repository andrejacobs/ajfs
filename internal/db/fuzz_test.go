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

package db_test

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrejacobs/ajfs/internal/app/config"
	"github.com/andrejacobs/ajfs/internal/app/scan"
	"github.com/andrejacobs/ajfs/internal/db"
	"github.com/andrejacobs/ajfs/internal/path"
	"github.com/andrejacobs/go-aj/ajhash"
	"github.com/stretchr/testify/require"
)

// FuzzOpenDatabase feeds damaged databases to the reader. Opening or reading
// a damaged database may fail, but it must never panic or allocate huge
// amounts of memory.
//
//	go test -run=^$ -fuzz=FuzzOpenDatabase -fuzztime=60s ./internal/db
func FuzzOpenDatabase(f *testing.F) {
	for _, hashes := range []bool{false, true} {
		dbPath := filepath.Join(f.TempDir(), "seed")
		require.NoError(f, scan.Run(scan.Config{
			CommonConfig: config.CommonConfig{
				DbPath: dbPath,
				Stdout: io.Discard,
				Stderr: io.Discard,
			},
			Root:            "../testdata/scan",
			CalculateHashes: hashes,
			Algo:            ajhash.AlgoSHA1,
		}))
		data, err := os.ReadFile(dbPath)
		require.NoError(f, err)
		f.Add(data)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		dbPath := filepath.Join(t.TempDir(), "fuzz")
		require.NoError(t, os.WriteFile(dbPath, data, 0o644))

		dbf, err := db.OpenDatabase(dbPath)
		if err != nil {
			return
		}
		defer dbf.Close()

		_ = dbf.VerifyChecksums()
		_ = dbf.ReadAllEntries(func(idx int, pi path.Info) error { return nil })
		for i := range dbf.EntriesCount() {
			if _, err := dbf.ReadEntryAtIndex(i); err != nil {
				break
			}
		}
		_, _ = dbf.CalculateStats()

		if dbf.Features().HasHashTable() {
			_, _ = dbf.HashTableAlgo()
			_, _ = dbf.ReadHashTable()
			_ = dbf.FindDuplicates(func(group int, idx int, pi path.Info, hash string) error { return nil })
			_ = dbf.EntriesNeedHashing(func(idx int, pi path.Info) error { return nil })
		}
	})
}
