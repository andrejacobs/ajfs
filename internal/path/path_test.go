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

package path_test

import (
	"crypto/sha1"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/andrejacobs/ajfs/internal/path"
	"github.com/stretchr/testify/assert"
)

func TestIdFromPath(t *testing.T) {
	id := path.IdFromPath("/usr/bin")
	assert.Equal(t, path.Id(sha1.Sum([]byte("/usr/bin"))), id)
}

func TestPathInfoEquals(t *testing.T) {
	p1 := path.Info{
		Id:      path.IdFromPath("a/b/c"),
		Path:    "a/b/c",
		Size:    42,
		Mode:    0644,
		ModTime: time.Now(),
	}

	p2 := path.Info{
		Id:      path.IdFromPath("a/b/c"),
		Path:    "a/b/c",
		Size:    42,
		Mode:    0644,
		ModTime: p1.ModTime,
	}

	assert.True(t, p1.Equals(&p2))
	assert.True(t, p2.Equals(&p1))

	assert.False(t, p1.Equals(&path.Info{
		Id:      path.IdFromPath("a/b/d"),
		Path:    "a/b/d",
		Size:    42,
		Mode:    0644,
		ModTime: p1.ModTime,
	}))

	assert.False(t, p1.Equals(&path.Info{
		Id:      path.IdFromPath("a/b/c"),
		Path:    "a/b/c",
		Size:    24,
		Mode:    0644,
		ModTime: p1.ModTime,
	}))

	assert.False(t, p1.Equals(&path.Info{
		Id:      path.IdFromPath("a/b/c"),
		Path:    "a/b/c",
		Size:    42,
		Mode:    0744,
		ModTime: p1.ModTime,
	}))

	assert.False(t, p1.Equals(&path.Info{
		Id:      path.IdFromPath("a/b/c"),
		Path:    "a/b/c",
		Size:    42,
		Mode:    0644,
		ModTime: p1.ModTime.Add(10 * time.Second),
	}))

}

func TestSlashHelpers(t *testing.T) {
	osPath := filepath.Join("a", "b", "c.txt")
	assert.Equal(t, "a/b/c.txt", path.FromOS(osPath))
	assert.Equal(t, osPath, path.ToOS("a/b/c.txt"))

	assert.Equal(t, "c.txt", path.Base("a/b/c.txt"))
	assert.Equal(t, []string{"a", "b", "c.txt"}, path.Split("a/b/c.txt"))

	matched, err := path.Match("a/*/c.txt", "a/b/c.txt")
	assert.NoError(t, err)
	assert.True(t, matched)

	matched, err = path.Match("*.txt", "a/b/c.txt")
	assert.NoError(t, err)
	assert.False(t, matched, "* must not match the separator")

	if runtime.GOOS != "windows" {
		// A backslash is a valid character in a file name on Unix and must be kept
		assert.Equal(t, `a\b`, path.FromOS(`a\b`))
	}
}

// The same relative path must produce the same stored path and Id on every OS.
func TestInfoFromWalkUsesSlashes(t *testing.T) {
	dir := t.TempDir()
	require := assert.New(t)

	full := filepath.Join(dir, "sub", "file.txt")
	require.NoError(os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(os.WriteFile(full, []byte("x"), 0o644))

	entries, err := os.ReadDir(filepath.Dir(full))
	require.NoError(err)
	require.Len(entries, 1)

	pi, err := path.InfoFromWalk(filepath.Join("sub", "file.txt"), entries[0])
	require.NoError(err)
	require.Equal("sub/file.txt", pi.Path)
	require.Equal(path.IdFromPath("sub/file.txt"), pi.Id)
}
