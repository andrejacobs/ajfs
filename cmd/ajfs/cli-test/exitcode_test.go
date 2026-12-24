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

package clitest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// run the executable and return the exit code, stdout and stderr.
func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(execPath, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		require.True(t, errors.As(err, &exitErr), "failed to run: %v", err)
		code = exitErr.ExitCode()
	}
	return code, stdout.String(), stderr.String()
}

func TestExitCodeError(t *testing.T) {
	code, stdout, stderr := run(t, "info", filepath.Join(t.TempDir(), "does-not-exist.ajfs"))
	assert.Equal(t, 1, code)
	assert.Empty(t, stdout, "errors must go to stderr")
	assert.Contains(t, stderr, "ERROR:")
	assert.NotContains(t, stderr, "Usage:", "runtime errors should not dump the usage")
}

func TestExitCodeFlagError(t *testing.T) {
	code, _, stderr := run(t, "scan", "--no-such-flag")
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr, "unknown flag")
	assert.Contains(t, stderr, "Usage:")
}

func TestExitCodePartialScan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permissions can't be removed this way on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644))
	locked := filepath.Join(root, "locked")
	require.NoError(t, os.Mkdir(locked, 0o755))
	require.NoError(t, os.Chmod(locked, 0))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	db := filepath.Join(t.TempDir(), "partial.ajfs")
	code, _, stderr := run(t, "scan", db, root)
	assert.Equal(t, 2, code)
	assert.Contains(t, stderr, "skipping")
	assert.FileExists(t, db)

	code, _, _ = run(t, "scan", "--strict", "--force", db, root)
	assert.Equal(t, 1, code)
}

func TestDiffExitCode(t *testing.T) {
	lhs := t.TempDir()
	rhs := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(lhs, "a.txt"), []byte("a"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(rhs, "a.txt"), []byte("a"), 0o644))

	// Without --exit-code differences don't change the exit code
	require.NoError(t, os.WriteFile(filepath.Join(rhs, "b.txt"), []byte("b"), 0o644))
	code, stdout, _ := run(t, "diff", lhs, rhs)
	assert.Equal(t, 0, code)
	assert.Contains(t, stdout, "b.txt")

	code, _, _ = run(t, "diff", "--exit-code", lhs, rhs)
	assert.Equal(t, 1, code)

	code, _, _ = run(t, "diff", "--exit-code", lhs, filepath.Join(rhs, "does-not-exist"))
	assert.Equal(t, 2, code)

	require.NoError(t, os.Remove(filepath.Join(rhs, "b.txt")))
	code, _, _ = run(t, "diff", "--exit-code", "-e=dl", "-e=fl", lhs, rhs)
	assert.Equal(t, 0, code)
}
