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

package path

import (
	slashpath "path"
	"path/filepath"
	"strings"
)

// Paths are stored in the database with '/' as the separator regardless of
// the operating system, so that databases created on different operating
// systems can be compared. Convert them with ToOS before using them with the
// file system (filepath.Join does this too).

// FromOS converts a path using the operating system's separator to the stored form.
func FromOS(p string) string {
	return filepath.ToSlash(p)
}

// ToOS converts a stored path to use the operating system's separator.
func ToOS(p string) string {
	return filepath.FromSlash(p)
}

// Base returns the last element of a stored path.
func Base(p string) string {
	return slashpath.Base(p)
}

// Split a stored path into its elements.
func Split(p string) []string {
	return strings.Split(p, "/")
}

// Match reports whether the stored path (or name) matches the shell pattern.
// See [path.Match] for the pattern syntax.
func Match(pattern string, p string) (bool, error) {
	return slashpath.Match(pattern, p)
}
