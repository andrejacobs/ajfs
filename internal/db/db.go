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

// Package db is responsible for creating and managing the underlying data storage required by ajfs as a single file.
package db

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/andrejacobs/ajfs/internal/path"
	"github.com/andrejacobs/go-aj/ajhash"
	"github.com/andrejacobs/go-aj/ajio/trackedoffset"
	"github.com/andrejacobs/go-aj/ajio/vardata"
	"github.com/andrejacobs/go-aj/ajmath/safe"
	"github.com/andrejacobs/go-aj/buildinfo"
)

// The underlying file format for the ajfs database:
//   Uses little endian
//   [c] means will be included in the file checksum
//   Feature will be checksummed individually
//
// prefix header
// header
// root [c]
// meta [c]
// entries [c]
// entry lookup table [c]
// [optional] hash table
// [optional] future features (without breaking existing databases)

// DatabaseFile is the underlying data storage used by ajfs as a single file.
//
// NOTE: The order of operations during the creation process is very important:
// - CreateDatabase
// - n * Write
// - [features]
// - Finish
// - Close
// .
type DatabaseFile struct {
	file *trackedoffset.File
	path string

	prefixHeader prefixHeader
	header       header
	root         rootEntry
	meta         MetaEntry

	entryLookups  []entryLookup
	entryIdLookup map[path.Id]EntryIndexAndOffset

	// only for creation
	creating       bool
	createFeatures FeatureFlags
	fileIndices    []uint32 // indices of path info entries that are files

	checksumHasher hash.Hash32
	checksumWriter io.Writer

	createHashTable createHashTable
	resuming        bool
}

// Create a new file
// If the file already exists then an error will be returned.
// path is the file path at which the database file will be created.
// root is the file path that the database will represents and that will be used to scan the file hierarchy.
// features indicate the expected features that will be present in the database.
func CreateDatabase(path string, root string, features FeatureFlags) (*DatabaseFile, error) {
	dbf, err := createDatabase(path, root, features)
	if err != nil {
		if (dbf != nil) && (dbf.file != nil) {
			// Remove the partially created file
			_ = dbf.file.Close()
			_ = os.Remove(path)
		}
		return nil, err
	}
	return dbf, nil
}

func createDatabase(path string, root string, features FeatureFlags) (*DatabaseFile, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("failed to get the absolute root path from %q. %w", root, err)
	}

	dbf := &DatabaseFile{
		path:           path,
		creating:       true,
		createFeatures: features,
	}

	dbf.file, err = trackedoffset.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		return dbf, fmt.Errorf("failed to create the ajfs database file. path: %q. %w", path, err)
	}

	dbf.checksumHasher = crc32.NewIEEE()
	dbf.checksumWriter = io.MultiWriter(dbf.file, dbf.checksumHasher)

	// Write prefix
	dbf.prefixHeader.init()
	if err := dbf.prefixHeader.write(dbf.file); err != nil {
		return dbf, fmt.Errorf("failed to write the ajfs prefix header. path: %q. %w", path, err)
	}

	// Write initial empty header (this should be updated before finishing the file)
	if err := dbf.header.write(dbf.file); err != nil {
		return dbf, fmt.Errorf("failed to write the ajfs header. path: %q. %w", path, err)
	}

	// Root entry
	dbf.root.path = absRoot
	if err := dbf.root.write(dbf.checksumWriter); err != nil {
		return dbf, fmt.Errorf("failed to write the ajfs root entry. path: %s. %w", path, err)
	}

	// Meta entry
	dbf.meta.init()
	if err := dbf.meta.write(dbf.checksumWriter); err != nil {
		return dbf, fmt.Errorf("failed to write the ajfs meta entry. path: %q. %w", path, err)
	}

	if err := dbf.file.Flush(); err != nil {
		return dbf, fmt.Errorf("failed to create the ajfs database. path: %q. %w", path, err)
	}

	// Determine the start of the path object entries
	dbf.header.EntriesOffset, err = safe.Uint64ToUint32(dbf.file.Offset())
	if err != nil {
		return dbf, fmt.Errorf("failed to set the ajfs EntriesOffset. %w", err)
	}

	dbf.entryLookups = make([]entryLookup, 0, 256)

	if dbf.createFeatures.HasHashTable() {
		dbf.fileIndices = make([]uint32, 0, 4096)
	}

	return dbf, nil
}

// Open an existing database file (as read-only) and check the signature is valid and the version is supported.
func OpenDatabase(path string) (*DatabaseFile, error) {
	dbf, err := openDatabase(path)
	if err != nil {
		if (dbf != nil) && (dbf.file != nil) {
			_ = dbf.file.Close()
		}
		return nil, err
	}
	return dbf, nil
}

func openDatabase(path string) (*DatabaseFile, error) {
	dbf := &DatabaseFile{
		path: path,
	}

	var err error
	dbf.file, err = trackedoffset.Open(path)
	if err != nil {
		return dbf, fmt.Errorf("failed to open the ajfs database file. path: %q. %w", path, err)
	}

	if err = dbf.readHeadersAndVerify(); err != nil {
		return dbf, err
	}

	return dbf, nil
}

// Open an existing database file (read-write) to resume processing of extra features.
func ResumeDatabase(path string) (*DatabaseFile, error) {
	dbf, err := resumeDatabase(path)
	if err != nil {
		if (dbf != nil) && (dbf.file != nil) {
			_ = dbf.file.Close()
		}
		return nil, err
	}
	return dbf, nil
}

func resumeDatabase(path string) (*DatabaseFile, error) {
	dbf := &DatabaseFile{
		path:     path,
		resuming: true,
	}

	var err error
	dbf.file, err = trackedoffset.OpenFile(path, os.O_RDWR|os.O_EXCL, 0)
	if err != nil {
		return dbf, fmt.Errorf("failed to open the ajfs database file. path: %q. %w", path, err)
	}

	if err = dbf.readHeadersAndVerify(); err != nil {
		return dbf, err
	}

	dbf.creating = true

	if dbf.Features().HasHashTable() {
		if err = dbf.resumeHashTable(); err != nil {
			return dbf, err
		}
	}

	return dbf, nil
}

// readPrefixHeader reads and checks the signature and version.
// Shared with FixDatabase.
func (dbf *DatabaseFile) readPrefixHeader() error {
	// Check the signature and version
	if err := dbf.prefixHeader.read(dbf.file); err != nil {
		return fmt.Errorf("error reading the ajfs prefix header. path: %q. %w", dbf.path, err)
	}
	if dbf.prefixHeader.Signature != signature {
		return fmt.Errorf("not a valid ajfs file (invalid signature %q, expected %q). path: %q", dbf.prefixHeader.Signature, signature, dbf.path)
	}
	if dbf.prefixHeader.Version > currentVersion {
		return fmt.Errorf("not a supported ajfs file (invalid version %d, expected <= %d). path: %q", dbf.prefixHeader.Version, currentVersion, dbf.path)
	}
	return nil
}

func (dbf *DatabaseFile) readHeadersAndVerify() error {
	if err := dbf.readPrefixHeader(); err != nil {
		return err
	}

	// Read the header
	if err := dbf.header.read(dbf.file); err != nil {
		return fmt.Errorf("failed to read the ajfs header. path: %q. %w", dbf.path, err)
	}

	if err := dbf.validateHeader(); err != nil {
		return fmt.Errorf("invalid ajfs header, the database might be damaged. path: %q. %w", dbf.path, err)
	}

	// Read the root info
	if err := dbf.root.read(dbf.file); err != nil {
		return fmt.Errorf("failed to read the ajfs root entry. path: %q. %w", dbf.path, err)
	}

	// Read the meta info
	if err := dbf.meta.read(dbf.file); err != nil {
		return fmt.Errorf("failed to read the ajfs meta entry. path: %q. %w", dbf.path, err)
	}

	// Read the entry offset table
	if err := dbf.readEntryLookupTable(); err != nil {
		return fmt.Errorf("failed to read the ajfs entry offset table. path: %q. %w", dbf.path, err)
	}

	return nil
}

// Sync pending writes and close the file.
func (dbf *DatabaseFile) Close() error {
	if dbf.file == nil {
		return nil
	}

	var err error
	if dbf.creating {
		err = dbf.finishWriting()
	}

	// Always close the file, even when finishing failed
	if closeErr := dbf.file.Close(); err == nil {
		err = closeErr
	}

	dbf.file = nil
	dbf.entryLookups = nil
	dbf.fileIndices = nil

	return err
}

func (dbf *DatabaseFile) finishWriting() error {
	if err := dbf.Flush(); err != nil {
		return err
	}

	if !dbf.resuming {
		if err := dbf.finishCreation(); err != nil {
			return err
		}
	}

	return dbf.file.Sync()
}

// Called when the app has to shutdown before the database could be created.
// This will remove the database file.
func (dbf *DatabaseFile) Interrupted() error {
	if dbf.file == nil {
		return nil
	}

	if err := dbf.file.Close(); err != nil {
		return err
	}

	if err := os.Remove(dbf.path); err != nil {
		return err
	}

	dbf.file = nil
	dbf.entryLookups = nil
	dbf.fileIndices = nil
	return nil
}

// Ensure unwritten data is written to the file on disk.
func (dbf *DatabaseFile) Flush() error {
	dbf.panicIfNotWriting()
	return dbf.file.Flush()
}

// File format version.
func (dbf *DatabaseFile) Version() int {
	return int(dbf.prefixHeader.Version)
}

// File path to the database.
func (dbf *DatabaseFile) Path() string {
	return dbf.path
}

// Features present in the database.
func (dbf *DatabaseFile) Features() FeatureFlags {
	return dbf.header.Features
}

// The file path that the database represents and that was used to scan the file hierarchy.
func (dbf *DatabaseFile) RootPath() string {
	return dbf.root.path
}

// Meta data about the database.
func (dbf *DatabaseFile) Meta() MetaEntry {
	return dbf.meta
}

// The number of path info entries.
func (dbf *DatabaseFile) EntriesCount() int {
	return int(dbf.header.EntriesCount)
}

// The number of path info entries that are files.
func (dbf *DatabaseFile) FileEntriesCount() int {
	return int(dbf.header.FileEntriesCount)
}

// Write the path info to the database.
func (dbf *DatabaseFile) WriteEntry(pi *path.Info) error {
	dbf.panicIfNotWriting()

	offset, err := safe.Uint64ToUint32(dbf.file.Offset())
	if err != nil {
		return err
	}
	dbf.entryLookups = append(dbf.entryLookups, entryLookup{
		Id:     pi.Id,
		Offset: offset,
	})

	index := dbf.header.EntriesCount

	entry := pathEntryFromPathInfo(pi)
	if err := entry.write(dbf.checksumWriter); err != nil {
		return err
	}

	dbf.header.EntriesCount, err = safe.Add32(dbf.header.EntriesCount, 1)
	if err != nil {
		return err
	}

	if pi.IsFile() {
		dbf.header.FileEntriesCount, err = safe.Add32(dbf.header.FileEntriesCount, 1)
		if err != nil {
			return err
		}

		if dbf.fileIndices != nil {
			dbf.fileIndices = append(dbf.fileIndices, index)
		}
	}

	return nil
}

// Read the path info object with the specified index.
func (dbf *DatabaseFile) ReadEntryAtIndex(idx int) (path.Info, error) {
	if (idx < 0) || (idx >= int(dbf.header.EntriesCount)) {
		panic(fmt.Sprintf("invalid index %d, EntriesCount = %d", idx, dbf.header.EntriesCount))
	}

	offset := dbf.entryLookups[idx].Offset
	_, err := dbf.file.Seek(int64(offset), io.SeekStart)
	if err != nil {
		return path.Info{}, fmt.Errorf("failed to read entry at index %d (offset %d). %w", idx, offset, err)
	}
	dbf.file.ResetReadBuffer()

	entry := pathEntry{}
	if err := entry.read(dbf.file); err != nil {
		return path.Info{}, fmt.Errorf("failed to read entry at index %d (offset %d). %w", idx, offset, err)
	}

	return pathInfoFromPathEntry(&entry), nil
}

// ErrNotFound is returned when a path entry could not be found in the database.
var ErrNotFound = errors.New("path entry not found")

// Read the path info object with the specified identifier.
// Returns [ErrNotFound] if the entry does not exist.
func (dbf *DatabaseFile) ReadEntryWithId(id path.Id) (path.Info, error) {
	v, exist := dbf.entryIdLookup[id]
	if !exist {
		return path.Info{}, ErrNotFound
	}

	_, err := dbf.file.Seek(int64(v.Offset), io.SeekStart)
	if err != nil {
		return path.Info{}, fmt.Errorf("failed to read entry at offset %d (index = %d). %w", v.Offset, v.Index, err)
	}
	dbf.file.ResetReadBuffer()

	entry := pathEntry{}
	if err := entry.read(dbf.file); err != nil {
		return path.Info{}, fmt.Errorf("failed to read entry at offset %d (index = %d). %w", v.Offset, v.Index, err)
	}

	return pathInfoFromPathEntry(&entry), nil
}

// Lookup the index and offset for a path entry with the specified identifier.
// Returns [ErrNotFound] if the entry does not exist.
func (dbf *DatabaseFile) FindEntryIndexAndOffset(id path.Id) (EntryIndexAndOffset, error) {
	v, exist := dbf.entryIdLookup[id]
	if !exist {
		return EntryIndexAndOffset{}, ErrNotFound
	}
	return v, nil
}

// ReadAllEntriesFn will be called by ReadAllEntries for each entry that was read from the database.
// idx Is the index of the entry.
// pi Is the path info object.
// Return [SkipAll] to stop reading all the entries.
type ReadAllEntriesFn func(idx int, pi path.Info) error

// Read all the path info objects from the database and call the callback function.
// If the callback function returns [SkipAll] then the reading process will be stopped and nil will be returned as the error.
func (dbf *DatabaseFile) ReadAllEntries(fn ReadAllEntriesFn) error {
	_, err := dbf.file.Seek(int64(dbf.header.EntriesOffset), io.SeekStart)
	if err != nil {
		return fmt.Errorf("failed to read all entries. %w", err)
	}
	dbf.file.ResetReadBuffer()

	for idx := range dbf.header.EntriesCount {
		entry := pathEntry{}
		if err := entry.read(dbf.file); err != nil {
			offset := dbf.file.Offset()
			return fmt.Errorf("failed to read entry at index %d (offset %d). %w", idx, offset, err)
		}

		if err := fn(int(idx), pathInfoFromPathEntry(&entry)); err != nil {
			if err == SkipAll {
				return nil
			}
			return err
		}
	}

	return nil
}

// Write the entries offset table after all path info objects have been written.
func (dbf *DatabaseFile) FinishEntries() error {
	if dbf.header.EntriesCount == 0 {
		return nil
	}

	if err := dbf.Flush(); err != nil {
		return fmt.Errorf("failed to finish writing the entries (flush). %w", err)
	}

	var err error
	dbf.header.EntriesLookupTableOffset, err = safe.Uint64ToUint32(dbf.file.Offset())
	if err != nil {
		return fmt.Errorf("failed to finish writing the entries (offset). %w", err)
	}

	if err := dbf.writeEntryLookupTable(); err != nil {
		return fmt.Errorf("failed to finish writing the entries (offset table). %w", err)
	}

	dbf.header.FeaturesOffset, err = safe.Uint64ToUint32(dbf.file.Offset())
	if err != nil {
		return fmt.Errorf("failed to finish writing the entries (features offset). %w", err)
	}

	return nil
}

var ErrInvalidChecksum = errors.New("ajfs database file does not match the stored checksum")

// Check the database file integrity and return [ErrInvalidChecksum] if the checksum does not match.
func (dbf *DatabaseFile) VerifyChecksums() error {
	offset := headerOffset() + headerSize()
	_, err := dbf.file.Seek(offset, io.SeekStart)
	if err != nil {
		return err
	}
	dbf.file.ResetReadBuffer()

	count := int64(dbf.header.FeaturesOffset) - offset

	hasher := crc32.NewIEEE()
	_, err = io.CopyN(hasher, dbf.file, count)
	if err != nil {
		return fmt.Errorf("failed to verify checksum. %w", err)
	}

	if hasher.Sum32() != dbf.header.Checksum {
		return ErrInvalidChecksum
	}

	return nil
}

//-----------------------------------------------------------------------------
// Helpers

// Map from a path's identifier to the path info entry.
type IdToInfoMap map[path.Id]path.Info

// Build a map from a path's identifier to the path info entry.
func (dbf *DatabaseFile) BuildIdToInfoMap() (IdToInfoMap, error) {
	result := make(IdToInfoMap, dbf.EntriesCount())

	err := dbf.ReadAllEntries(func(idx int, pi path.Info) error {
		result[pi.Id] = pi
		return nil
	})
	if err != nil {
		return nil, err
	}

	return result, nil
}

//-----------------------------------------------------------------------------

// Update the header.
func (dbf *DatabaseFile) finishCreation() error {
	dbf.panicIfNotWriting()

	if (dbf.header.EntriesCount > 0) && (dbf.header.EntriesLookupTableOffset == 0) {
		panic("FinishEntries was never called")
	}

	if dbf.createFeatures != dbf.header.Features {
		panic(fmt.Sprintf("not all the expected features were created. expected = %d, actual = %d", dbf.createFeatures, dbf.header.Features))
	}

	if dbf.header.Features.HasHashTable() && (dbf.header.HashTableOffset == 0) {
		panic("hash table was not written")
	}

	dbf.header.Checksum = dbf.checksumHasher.Sum32()

	// Update the header
	_, err := dbf.file.Seek(headerOffset(), io.SeekStart)
	if err != nil {
		return fmt.Errorf("failed to finish creating the ajfs database. failed to seek to header offset. %w", err)
	}
	dbf.file.ResetWriteBuffer()

	if err := dbf.header.write(dbf.file); err != nil {
		return fmt.Errorf("failed to update the ajfs header. %w", err)
	}

	if err := dbf.Flush(); err != nil {
		return err
	}

	return nil
}

// Read the entry offset table.
func (dbf *DatabaseFile) readEntryLookupTable() error {
	if dbf.header.EntriesCount == 0 {
		return nil
	}

	_, err := dbf.file.Seek(int64(dbf.header.EntriesLookupTableOffset), io.SeekStart)
	if err != nil {
		return fmt.Errorf("failed to read the entry lookup table. %w", err)
	}
	dbf.file.ResetReadBuffer()

	// Check 1st sentinel
	var s [4]byte
	_, err = io.ReadFull(dbf.file, s[:])
	if err != nil {
		return fmt.Errorf("failed to read the entry lookup table (1st sentinel). %w", err)
	}
	if s != sentinel {
		return fmt.Errorf("failed to read the entry lookup table (1st sentinel %q does not match %q)", s, sentinel)
	}

	dbf.entryLookups = make([]entryLookup, dbf.header.EntriesCount)
	dbf.entryIdLookup = make(map[path.Id]EntryIndexAndOffset, dbf.header.EntriesCount)

	for i := range dbf.header.EntriesCount {
		entry := &dbf.entryLookups[i]

		err := entry.read(dbf.file)
		if err != nil {
			return fmt.Errorf("failed to read the entry lookup table (near index %d). %w", i, err)
		}

		dbf.entryIdLookup[entry.Id] = EntryIndexAndOffset{
			Index:  i,
			Offset: entry.Offset,
		}
	}

	// Check 2nd sentinel
	_, err = io.ReadFull(dbf.file, s[:])
	if err != nil {
		return fmt.Errorf("failed to read the entry lookup table (2nd sentinel). %w", err)
	}
	if s != sentinel {
		return fmt.Errorf("failed to read the entry lookup table (2nd sentinel %q does not match %q)", s, sentinel)
	}

	return nil
}

// Write the entry lookup table.
func (dbf *DatabaseFile) writeEntryLookupTable() error {
	if dbf.header.EntriesCount == 0 {
		return nil
	}

	// 1st sentinel
	_, err := dbf.checksumWriter.Write(sentinel[:])
	if err != nil {
		return fmt.Errorf("failed to finish writing the entries (1st sentinel). %w", err)
	}

	for idx, entryLU := range dbf.entryLookups {
		err := entryLU.write(dbf.checksumWriter)
		if err != nil {
			return fmt.Errorf("failed to write the entries lookup table (index = %d). %w", idx, err)
		}
	}

	// 2nd sentinel
	_, err = dbf.checksumWriter.Write(sentinel[:])
	if err != nil {
		return fmt.Errorf("failed to finish writing the entries lookup table (2nd sentinel). %w", err)
	}

	if err := dbf.Flush(); err != nil {
		return fmt.Errorf("failed to finish writing the entries lookup table (flush). %w", err)
	}

	return nil
}

// Panic if the database was not opened for creation (as in file writing).
func (dbf *DatabaseFile) panicIfNotWriting() {
	if !dbf.creating {
		panic("database was not opened for writing")
	}
}

//-----------------------------------------------------------------------------
// Prefix Header

// First part of the file to identify the type and version of the format.
type prefixHeader struct {
	Signature [4]byte // AJFS
	Version   uint16  // Version of the file format
}

func (s *prefixHeader) init() {
	s.Signature = signature
	s.Version = currentVersion
}

func (s *prefixHeader) read(r io.Reader) error {
	return binary.Read(r, binary.LittleEndian, s)
}

func (s *prefixHeader) write(w io.Writer) error {
	return binary.Write(w, binary.LittleEndian, s)
}

//-----------------------------------------------------------------------------
// Header (version 1)

type header struct {
	Checksum                 uint32 // Checksum used to check file integrity.
	EntriesCount             uint32 // The number of path objects. Based on inode max limit of 2^32
	FileEntriesCount         uint32 // The number of path objects that are just files.
	EntriesOffset            uint32 // The offset in bytes at which the path objects start. Based on limit of database file being max 4GB
	EntriesLookupTableOffset uint32 // The offset to the entries lookup table

	Features       FeatureFlags // Feature flags
	FeaturesOffset uint32       // Start of features

	HashTableOffset uint32 // The start of the hash table

	FeatureReserved [8]uint32 // 8x feature offsets reserved for future use without breaking backwards compatibility
}

func (s *header) read(r io.Reader) error {
	return binary.Read(r, binary.LittleEndian, s)
}

func (s *header) write(w io.Writer) error {
	return binary.Write(w, binary.LittleEndian, s)
}

func headerOffset() int64 {
	return int64(binary.Size(prefixHeader{}))
}

func headerSize() int64 {
	return int64(binary.Size(header{}))
}

//-----------------------------------------------------------------------------
// Root entry

type rootEntry struct {
	// The following fields will be written as the size of the data varint followed by the encoded form of the data
	path string
}

func (s *rootEntry) read(r vardata.Reader) error {
	path, err := readVarString(r)
	if err != nil {
		return fmt.Errorf("failed to read the root path. %w", err)
	}
	s.path = path
	return nil
}

func (s *rootEntry) write(w io.Writer) error {
	err := writeVarString(w, s.path)
	if err != nil {
		return fmt.Errorf("failed to write the root path. %w", err)
	}
	return nil
}

//-----------------------------------------------------------------------------
// Meta entry

// Meta info about how the database was created.
type MetaEntry struct {
	// The following fields will be written as the size of the data varint followed by the encoded form of the data
	Tool      string    `json:"tool"`      // The tool used to create or update the database (e.g ajfs: v1.0.42)
	OS        string    `json:"os"`        // The operating system (e.g. darwin, linux, windows etc.)
	Arch      string    `json:"arch"`      // The architecture (e.g. arm64 etc.)
	CreatedAt time.Time `json:"createdAt"` // Time of database creation (this is captured instead of relying on the file system time)

	// NOTE: You can see the list of GOOS values at: https://github.com/golang/go/blob/master/src/go/build/syslist.go
}

func (s *MetaEntry) init() {
	s.Tool = toolMeta
	s.OS = runtime.GOOS
	s.Arch = runtime.GOARCH
	s.CreatedAt = time.Now()
}

func (s *MetaEntry) read(r vardata.Reader) error {
	tool, err := readVarString(r)
	if err != nil {
		return fmt.Errorf("failed to read the tool info. %w", err)
	}
	s.Tool = tool

	os, err := readVarString(r)
	if err != nil {
		return fmt.Errorf("failed to read the operating system. %w", err)
	}
	s.OS = os

	arch, err := readVarString(r)
	if err != nil {
		return fmt.Errorf("failed to read the architecture. %w", err)
	}
	s.Arch = arch

	data, err := readVarData(r)
	if err != nil {
		return fmt.Errorf("failed to read creation time. %w", err)
	}
	if err := s.CreatedAt.UnmarshalBinary(data); err != nil {
		return fmt.Errorf("failed to read creation time (decoding failed). %w", err)
	}

	return nil
}

func (s *MetaEntry) write(w io.Writer) error {
	err := writeVarString(w, s.Tool)
	if err != nil {
		return fmt.Errorf("failed to write the tool info. %w", err)
	}

	err = writeVarString(w, s.OS)
	if err != nil {
		return fmt.Errorf("failed to write the operating system. %w", err)
	}

	err = writeVarString(w, s.Arch)
	if err != nil {
		return fmt.Errorf("failed to write the architecture. %w", err)
	}

	data, err := s.CreatedAt.MarshalBinary()
	if err != nil {
		return fmt.Errorf("failed to write creation time (encoding failed). %w", err)
	}
	if err := writeVarData(w, data); err != nil {
		return fmt.Errorf("failed to write creation time. %w", err)
	}

	return nil
}

//-----------------------------------------------------------------------------
// Path info

// Path entry.
type pathEntry struct {
	header pathEntryHeader // fixed size struct to make serialization easier

	// The following fields will be written as the size of the data varint followed by the encoded form of the data
	modTime time.Time // Last modification time.
	path    string    // The file system path.
}

type pathEntryHeader struct {
	Id   path.Id // The unique identifier
	Size uint64  // Size in bytes, if it is a file
	Type fs.FileMode
	Mode fs.FileMode
}

func (s *pathEntry) read(r vardata.Reader) error {
	if err := binary.Read(r, binary.LittleEndian, &s.header); err != nil {
		return fmt.Errorf("failed to read path entry header. %w", err)
	}

	// ModTime
	data, err := readVarData(r)
	if err != nil {
		return fmt.Errorf("failed to read path entry modification time. %w", err)
	}
	if err := s.modTime.UnmarshalBinary(data); err != nil {
		return fmt.Errorf("failed to read path entry modification time (decoding failed). %w", err)
	}

	// Path
	data, err = readVarData(r)
	if err != nil {
		return fmt.Errorf("failed to read path entry's path string. %w", err)
	}

	s.path = string(data)
	return nil
}

func (s *pathEntry) write(w io.Writer) error {
	if err := binary.Write(w, binary.LittleEndian, s.header); err != nil {
		return fmt.Errorf("failed to write path entry header. path: %q. %w", s.path, err)
	}

	// ModTime
	data, err := s.modTime.MarshalBinary()
	if err != nil {
		return fmt.Errorf("failed to write path entry modification time (encoding failed). path: %q. %w", s.path, err)
	}
	if err := writeVarData(w, data); err != nil {
		return fmt.Errorf("failed to write path entry modification time. path: %q. %w", s.path, err)
	}

	// Path
	if err := writeVarString(w, s.path); err != nil {
		return fmt.Errorf("failed to write path entry's path string. path: %q. %w", s.path, err)
	}

	return nil
}

//-----------------------------------------------------------------------------
// Entry lookup table

type entryLookup struct {
	Id     path.Id // The unique identifier
	Offset uint32  // Offset in the file where the entry can be found
}

func (s *entryLookup) read(r vardata.Reader) error {
	if err := binary.Read(r, binary.LittleEndian, s); err != nil {
		return fmt.Errorf("failed to read entry lookup. %w", err)
	}

	return nil
}

func (s *entryLookup) write(w io.Writer) error {
	if err := binary.Write(w, binary.LittleEndian, s); err != nil {
		return fmt.Errorf("failed to write entry lookup. %w", err)
	}
	return nil
}

type EntryIndexAndOffset struct {
	Index  uint32 // Index of the path info entry.
	Offset uint32 // Offset in the file where the entry can be found
}

//-----------------------------------------------------------------------------
// Feature flags

type FeatureFlags uint16

const (
	FeatureJustEntries = 0         // Contains no extra features. Only path info entries.
	FeatureHashTable   = 1 << iota // Contains the calculated file hash signatures for the path objects.
)

func (f FeatureFlags) HasHashTable() bool {
	return (f & FeatureHashTable) != 0
}

//-----------------------------------------------------------------------------
// Helpers

// Convert from path.PathInfo to pathEntry.
func pathEntryFromPathInfo(i *path.Info) pathEntry {
	result := pathEntry{
		header: pathEntryHeader{
			Id:   i.Id,
			Size: i.Size,
			Mode: i.Mode,
		},
		modTime: i.ModTime,
		path:    i.Path,
	}
	return result
}

// Convert from pathEntry to path.PathInfo.
func pathInfoFromPathEntry(e *pathEntry) path.Info {
	result := path.Info{
		Id:      e.header.Id,
		Size:    e.header.Size,
		Mode:    e.header.Mode,
		ModTime: e.modTime,
		Path:    e.path,
	}
	return result
}

//-----------------------------------------------------------------------------
// Constants and Misc

var (
	SkipAll = fs.SkipAll
)

var (
	signature = [4]byte{0x41, 0x4A, 0x46, 0x53} // AJFS
	sentinel  = [4]byte{0x41, 0x4A, 0x43, 0x43} // AJCC (as in interrupt 3 0xCC :-)
	varData   = vardata.NewVariableData()
)

var toolMeta = fmt.Sprintf("ajfs: %s", buildinfo.VersionString())

const (
	currentVersion = uint16(1)
)

//-----------------------------------------------------------------------------
// Validation

// Every entry takes at least this many bytes in the entry lookup table.
var entryLookupSize = uint64(binary.Size(entryLookup{})) //nolint:gosec // G115: a small, fixed struct size

// validateHeader does basic sanity checks on the header that was read from
// disk, before any of its values are used to allocate memory or to seek.
func (dbf *DatabaseFile) validateHeader() error {
	fi, err := dbf.file.Stat()
	if err != nil {
		return err
	}
	fileSize := uint64(fi.Size()) //nolint:gosec // disable G115 (file sizes are never negative)
	h := &dbf.header

	if h.Features&^FeatureFlags(FeatureHashTable) != 0 {
		return fmt.Errorf("unknown feature flags %#x", h.Features)
	}
	if h.FileEntriesCount > h.EntriesCount {
		return fmt.Errorf("file entries count %d is bigger than the entries count %d", h.FileEntriesCount, h.EntriesCount)
	}

	for name, offset := range map[string]uint32{
		"entries":      h.EntriesOffset,
		"lookup table": h.EntriesLookupTableOffset,
		"features":     h.FeaturesOffset,
		"hash table":   h.HashTableOffset,
	} {
		if uint64(offset) > fileSize {
			return fmt.Errorf("%s offset %d is beyond the end of the file (%d bytes)", name, offset, fileSize)
		}
	}

	if uint64(h.EntriesCount)*entryLookupSize > fileSize {
		return fmt.Errorf("entries count %d does not fit inside of the file (%d bytes)", h.EntriesCount, fileSize)
	}

	if h.Features.HasHashTable() && (h.HashTableOffset == 0) {
		return fmt.Errorf("the hash table feature is set but the hash table offset is 0")
	}

	return nil
}

// validAlgo reports whether the hashing algorithm read from disk is one that is supported.
func validAlgo(algo ajhash.Algo) bool {
	switch algo {
	case ajhash.AlgoSHA1, ajhash.AlgoSHA256, ajhash.AlgoSHA512:
		return true
	default:
		return false
	}
}
