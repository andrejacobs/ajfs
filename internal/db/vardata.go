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

package db

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/andrejacobs/go-aj/ajio/vardata"
)

// maxVarDataLen is the maximum size of a single variable sized field (paths,
// tool name, times etc.). It is far bigger than any real path, but protects
// against a corrupt or malicious database causing huge memory allocations.
const maxVarDataLen = 1 << 20 // 1 MiB

// readVarData reads a uvarint length prefixed field, as written by
// vardata.VariableData, and refuses lengths above maxVarDataLen.
func readVarData(r vardata.Reader) ([]byte, error) {
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return nil, fmt.Errorf("failed to read the size of the data. %w", err)
	}
	if n > maxVarDataLen {
		return nil, fmt.Errorf("invalid data size %d (maximum is %d), the database might be damaged", n, maxVarDataLen)
	}

	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, fmt.Errorf("failed to read the expected size %d of data. %w", n, err)
	}
	return buf, nil
}

func readVarString(r vardata.Reader) (string, error) {
	data, err := readVarData(r)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// writeVarData writes a length prefixed field and refuses data that
// readVarData would not be able to read back.
func writeVarData(w io.Writer, data []byte) error {
	if len(data) > maxVarDataLen {
		return fmt.Errorf("data size %d exceeds the maximum of %d", len(data), maxVarDataLen)
	}
	_, err := varData.Write(w, data)
	return err
}

func writeVarString(w io.Writer, s string) error {
	if len(s) > maxVarDataLen {
		return fmt.Errorf("data size %d exceeds the maximum of %d", len(s), maxVarDataLen)
	}
	_, err := varData.WriteString(w, s)
	return err
}
