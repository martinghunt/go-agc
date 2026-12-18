package agc

// Wire encodings in this file are derived from REFRESH Bioinformatics Group's
// AGC archive.cpp and collection.h, distributed under the MIT license. See
// THIRD_PARTY_NOTICES.md and third_party/agc.LICENSE.

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"
)

const (
	maxFooterSize = 256 << 20
	// maxIndexPrealloc bounds the streams and parts reserved before the
	// footer is read. Larger footers grow as their records are read, so
	// memory follows the footer's actual contents, which maxFooterSize and
	// each record's minimum size bound.
	maxIndexPrealloc = 1 << 20
)

type archivePart struct {
	offset uint64
	size   uint64
}

// partRange is a stream's parts: parts[start : start+n] of the index.
type partRange struct {
	start, n uint32
}

// groupStream is a segment group's reference ('r') or delta ('d') stream.
type groupStream struct {
	group uint32
	kind  byte
	parts partRange
}

// archiveIndex locates every stream's parts. An archive has one or two
// streams per segment group, so those are kept in a table sorted by group
// rather than by name, a few bytes each; other streams are looked up by name.
type archiveIndex struct {
	named   map[string]partRange
	groups  []groupStream
	parts   []archivePart
	dataEnd uint64
}

func readArchiveIndex(r io.ReaderAt, size int64) (archiveIndex, error) {
	if size < 8 {
		return archiveIndex{}, fmt.Errorf("%w: file is %d bytes; footer length requires 8", ErrCorruptArchive, size)
	}
	var tail [8]byte
	if err := readAtFull(r, tail[:], size-8); err != nil {
		return archiveIndex{}, fmt.Errorf("%w: read footer length: %v", ErrCorruptArchive, err)
	}
	footerSize := binary.LittleEndian.Uint64(tail[:])
	if footerSize == 0 || footerSize > uint64(size-8) || footerSize > maxFooterSize || footerSize > uint64(math.MaxInt) {
		return archiveIndex{}, fmt.Errorf("%w: invalid footer length %d for file size %d", ErrCorruptArchive, footerSize, size)
	}
	footerStart := uint64(size-8) - footerSize
	footer := make([]byte, int(footerSize))
	if err := readAtFull(r, footer, int64(footerStart)); err != nil {
		return archiveIndex{}, fmt.Errorf("%w: read footer: %v", ErrCorruptArchive, err)
	}
	c := byteCursor{data: footer}
	streamCount, err := c.archiveUint()
	if err != nil || streamCount > uint64(c.remaining()/4) {
		return archiveIndex{}, fmt.Errorf("%w: invalid stream count", ErrCorruptArchive)
	}
	// Nearly every stream is a segment group's, so sizing for streamCount
	// of them (each with a part or two) avoids regrowing; names are only
	// copied out for the few named streams.
	index := archiveIndex{
		named:   make(map[string]partRange),
		dataEnd: footerStart,
		groups:  make([]groupStream, 0, min(maxIndexPrealloc, streamCount)),
		parts:   make([]archivePart, 0, min(maxIndexPrealloc, streamCount+streamCount/2)),
	}
	for i := uint64(0); i < streamCount; i++ {
		nameBytes, err := c.cstringBytes()
		if err != nil || len(nameBytes) == 0 {
			return archiveIndex{}, fmt.Errorf("%w: invalid stream %d name", ErrCorruptArchive, i)
		}
		partCount, err := c.archiveUint()
		// Part ranges index parts with uint32.
		if err != nil || partCount > uint64(c.remaining()/2) || partCount > math.MaxUint32-uint64(len(index.parts)) {
			return archiveIndex{}, fmt.Errorf("%w: invalid part count for stream %q", ErrCorruptArchive, nameBytes)
		}
		if _, err := c.archiveUint(); err != nil { // aggregate raw size, unused by the reader
			return archiveIndex{}, fmt.Errorf("%w: invalid raw size for stream %q", ErrCorruptArchive, nameBytes)
		}
		r := partRange{start: uint32(len(index.parts)), n: uint32(partCount)}
		for j := uint64(0); j < partCount; j++ {
			offset, err := c.archiveUint()
			if err != nil {
				return archiveIndex{}, fmt.Errorf("%w: invalid offset for %q part %d", ErrCorruptArchive, nameBytes, j)
			}
			partSize, err := c.archiveUint()
			if err != nil || offset > footerStart || partSize > footerStart-offset || (partSize != 0 && partSize+1 > footerStart-offset) {
				return archiveIndex{}, fmt.Errorf("%w: invalid bounds for %q part %d", ErrCorruptArchive, nameBytes, j)
			}
			index.parts = append(index.parts, archivePart{offset: offset, size: partSize})
		}
		if err := index.addStream(nameBytes, r); err != nil {
			return archiveIndex{}, err
		}
	}
	if !c.empty() {
		return archiveIndex{}, fmt.Errorf("%w: trailing footer data", ErrCorruptArchive)
	}
	if err := index.finish(); err != nil {
		return archiveIndex{}, err
	}
	return index, nil
}

func (i *archiveIndex) addStream(nameBytes []byte, parts partRange) error {
	if group, kind, ok := canonicalGroupStreamBytes(nameBytes); ok {
		i.groups = append(i.groups, groupStream{group: group, kind: kind, parts: parts})
		return nil
	}
	name := string(nameBytes)
	if _, exists := i.named[name]; exists {
		return fmt.Errorf("%w: duplicate stream %q", ErrCorruptArchive, name)
	}
	i.named[name] = parts
	return nil
}

func (i *archiveIndex) finish() error {
	// AGC writes group streams in this order, so they rarely need sorting.
	if !slices.IsSortedFunc(i.groups, compareGroupStreams) {
		slices.SortFunc(i.groups, compareGroupStreams)
	}
	for j := 1; j < len(i.groups); j++ {
		if a, b := i.groups[j-1], i.groups[j]; a.group == b.group && a.kind == b.kind {
			return fmt.Errorf("%w: duplicate stream %q", ErrCorruptArchive, segmentStreamName(a.group, a.kind))
		}
	}
	// Drop spare capacity, if much is left.
	if cap(i.groups) > len(i.groups)+len(i.groups)/8 {
		i.groups = slices.Clone(i.groups)
	}
	if cap(i.parts) > len(i.parts)+len(i.parts)/8 {
		i.parts = slices.Clone(i.parts)
	}
	return nil
}

// canonicalGroupStream parses a segment group's stream name, accepting only
// the spelling segmentStreamName produces.
func canonicalGroupStream(name string) (uint32, byte, bool) {
	return canonicalGroupStreamBytes([]byte(name))
}

// streamDigitValue maps a stream-name digit to its value, or 0xff.
var streamDigitValue = func() (t [256]byte) {
	for i := range t {
		t[i] = 0xff
	}
	for i := range len(segmentStreamDigits) {
		t[segmentStreamDigits[i]] = byte(i)
	}
	return t
}()

// canonicalGroupStreamBytes is canonicalGroupStream without allocating:
// 'x', then the group's base-64 digits, least significant first, with no
// leading (final) zero digit, then the kind ('r' or 'd').
func canonicalGroupStreamBytes(name []byte) (uint32, byte, bool) {
	n := len(name)
	if n < 3 || n > 8 || name[0] != 'x' || (name[n-1] != 'r' && name[n-1] != 'd') {
		return 0, 0, false
	}
	digits := name[1 : n-1]
	if len(digits) > 1 && digits[len(digits)-1] == segmentStreamDigits[0] {
		return 0, 0, false // a leading zero digit
	}
	var id uint64
	for i := len(digits) - 1; i >= 0; i-- {
		d := streamDigitValue[digits[i]]
		if d == 0xff {
			return 0, 0, false
		}
		id = id*64 + uint64(d)
	}
	if id > math.MaxUint32 {
		return 0, 0, false
	}
	return uint32(id), name[n-1], true
}

// compareGroupStreams orders group streams by group, then the reference
// stream ('r') before the delta stream ('d'), the order AGC writes them in.
func compareGroupStreams(a, b groupStream) int {
	return cmp.Or(cmp.Compare(a.group, b.group), cmp.Compare(b.kind, a.kind))
}

// stream returns a group stream's parts.
func (i archiveIndex) stream(group uint32, kind byte) (partRange, bool) {
	j, ok := slices.BinarySearchFunc(i.groups, groupStream{group: group, kind: kind}, compareGroupStreams)
	if !ok {
		return partRange{}, false
	}
	return i.groups[j].parts, true
}

// groupParts returns the number of parts in a group stream, 0 if absent.
func (i archiveIndex) groupParts(group uint32, kind byte) int {
	r, _ := i.stream(group, kind)
	return int(r.n)
}

// groupPart returns part partNumber of a group stream.
func (i archiveIndex) groupPart(group uint32, kind byte, partNumber int) (archivePart, error) {
	r, ok := i.stream(group, kind)
	if !ok {
		return archivePart{}, fmt.Errorf("%w: missing %s stream", ErrCorruptArchive, segmentStreamName(group, kind))
	}
	if partNumber < 0 || partNumber >= int(r.n) {
		return archivePart{}, fmt.Errorf("%w: missing %s part %d", ErrCorruptArchive, segmentStreamName(group, kind), partNumber)
	}
	return i.parts[int(r.start)+partNumber], nil
}

func (i archiveIndex) part(streamName string, partNumber int) (archivePart, error) {
	if group, kind, ok := canonicalGroupStream(streamName); ok {
		return i.groupPart(group, kind, partNumber)
	}
	r, ok := i.named[streamName]
	if !ok {
		return archivePart{}, fmt.Errorf("%w: missing %s stream", ErrCorruptArchive, streamName)
	}
	if partNumber < 0 || partNumber >= int(r.n) {
		return archivePart{}, fmt.Errorf("%w: missing %s part %d", ErrCorruptArchive, streamName, partNumber)
	}
	return i.parts[int(r.start)+partNumber], nil
}

func readPart(r io.ReaderAt, dataEnd uint64, part archivePart, maxSize uint64) ([]byte, uint64, error) {
	if part.size == 0 {
		return nil, 0, nil
	}
	if part.offset >= dataEnd || part.size > maxSize || part.size > uint64(math.MaxInt-9) {
		return nil, 0, fmt.Errorf("%w: invalid part metadata or size", ErrCorruptArchive)
	}
	if part.size+1 > dataEnd-part.offset {
		return nil, 0, fmt.Errorf("%w: invalid part metadata or size", ErrCorruptArchive)
	}
	buf := make([]byte, int(part.size)+9)
	first := int(part.size) + 1
	if err := readAtFull(r, buf[:first], int64(part.offset)); err != nil {
		return nil, 0, fmt.Errorf("%w: read part: %v", ErrCorruptArchive, err)
	}
	n := int(buf[0])
	if n > 8 || uint64(n) > dataEnd-part.offset-uint64(first) {
		return nil, 0, fmt.Errorf("%w: invalid part metadata or size", ErrCorruptArchive)
	}
	if n > 0 {
		if err := readAtFull(r, buf[first:first+n], int64(part.offset)+int64(first)); err != nil {
			return nil, 0, fmt.Errorf("%w: read part: %v", ErrCorruptArchive, err)
		}
	}
	var metadata uint64
	for _, b := range buf[1 : 1+n] {
		metadata = metadata<<8 | uint64(b)
	}
	return buf[1+n : 1+n+int(part.size) : 1+n+int(part.size)], metadata, nil
}

func readAtFull(r io.ReaderAt, p []byte, off int64) error {
	if len(p) == 0 {
		return nil
	}
	n, err := r.ReadAt(p, off)
	if n != len(p) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	return nil
}

type byteCursor struct {
	data []byte
	pos  int
}

func (c *byteCursor) remaining() int { return len(c.data) - c.pos }
func (c *byteCursor) empty() bool    { return c.pos == len(c.data) }

func (c *byteCursor) archiveUint() (uint64, error) {
	if c.remaining() < 1 {
		return 0, fmt.Errorf("%w: truncated integer", ErrCorruptArchive)
	}
	n := int(c.data[c.pos])
	c.pos++
	if n > 8 || c.remaining() < n {
		return 0, fmt.Errorf("%w: invalid integer length %d", ErrCorruptArchive, n)
	}
	var value uint64
	for _, b := range c.data[c.pos : c.pos+n] {
		value = value<<8 | uint64(b)
	}
	c.pos += n
	return value, nil
}

func (c *byteCursor) cstring() (string, error) {
	value, err := c.cstringBytes()
	return string(value), err
}

func (c *byteCursor) cstringBytes() ([]byte, error) {
	start := c.pos
	end := bytes.IndexByte(c.data[start:], 0)
	if end < 0 {
		c.pos = len(c.data)
		return nil, fmt.Errorf("%w: unterminated string", ErrCorruptArchive)
	}
	c.pos = start + end + 1
	return c.data[start : start+end], nil
}

func (c *byteCursor) collectionUint() (uint32, error) {
	if c.remaining() < 1 {
		return 0, fmt.Errorf("%w: truncated collection integer", ErrCorruptArchive)
	}
	first := c.data[c.pos]
	length := [...]int{1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 4, 5}[first>>4]
	if c.remaining() < length {
		return 0, fmt.Errorf("%w: truncated collection integer", ErrCorruptArchive)
	}
	var value uint32
	switch length {
	case 1:
		value = uint32(first)
	case 2:
		value = uint32(first&0x3f)<<8 | uint32(c.data[c.pos+1])
		value += 1 << 7
	case 3:
		value = uint32(first&0x1f)<<16 | uint32(c.data[c.pos+1])<<8 | uint32(c.data[c.pos+2])
		value += (1 << 7) + (1 << 14)
	case 4:
		value = uint32(first&0x0f)<<24 | uint32(c.data[c.pos+1])<<16 | uint32(c.data[c.pos+2])<<8 | uint32(c.data[c.pos+3])
		value += (1 << 7) + (1 << 14) + (1 << 21)
	case 5:
		value = binary.BigEndian.Uint32(c.data[c.pos+1 : c.pos+5])
		value += (1 << 7) + (1 << 14) + (1 << 21) + (1 << 28)
	}
	c.pos += length
	return value, nil
}
