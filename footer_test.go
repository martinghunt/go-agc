package agc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

type footerStream struct {
	name  string
	parts []archivePart
}

func appendTestFooter(data []byte, streams []footerStream) []byte {
	start := len(data)
	data = appendTestArchiveUint(data, uint64(len(streams)))
	for _, stream := range streams {
		data = append(data, stream.name...)
		data = append(data, 0)
		data = appendTestArchiveUint(data, uint64(len(stream.parts)))
		data = appendTestArchiveUint(data, 0)
		for _, part := range stream.parts {
			data = appendTestArchiveUint(data, part.offset)
			data = appendTestArchiveUint(data, part.size)
		}
	}
	return binary.LittleEndian.AppendUint64(data, uint64(len(data)-start))
}

func manyGroupStreams() []byte {
	streams := make([]footerStream, 4096)
	for i := range streams {
		streams[i] = footerStream{segmentStreamName(uint32(i), 'd'), []archivePart{{size: 1}}}
	}
	return appendTestFooter([]byte{0, 0}, streams)
}

func TestReadArchiveIndex_GivenManyGroupStreams_WhenOpened_ThenAllocationsDoNotScalePerStream(t *testing.T) {
	data := manyGroupStreams()
	reader := bytes.NewReader(data)
	allocs := testing.AllocsPerRun(5, func() {
		if _, err := readArchiveIndex(reader, int64(len(data))); err != nil {
			t.Fatal(err)
		}
	})
	if allocs > 32 {
		t.Fatalf("allocations per footer = %.0f, want at most 32 for 4096 group streams", allocs)
	}
}

func TestReadArchiveIndex_GivenUnsortedMixedStreams_WhenOpened_ThenKeepsEachPart(t *testing.T) {
	data := appendTestFooter(make([]byte, 6), []footerStream{
		{"x#####3d", []archivePart{{offset: 4, size: 1}}},
		{"xGr", []archivePart{{offset: 2, size: 1}}},
		{"xG0r", []archivePart{{offset: 0, size: 1}}},
		{"xGd", []archivePart{{offset: 2, size: 1}, {offset: 4, size: 1}}},
		{"x0d", nil},
		{"params", []archivePart{{offset: 0, size: 1}}},
	})
	index, err := readArchiveIndex(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		partNumber int
		offset     uint64
	}{
		{"x#####3d", 0, 4}, {"xGr", 0, 2}, {"xG0r", 0, 0},
		{"xGd", 1, 4}, {"params", 0, 0},
	} {
		part, err := index.part(tt.name, tt.partNumber)
		if err != nil || part != (archivePart{offset: tt.offset, size: 1}) {
			t.Errorf("part(%q, %d) = %+v, %v", tt.name, tt.partNumber, part, err)
		}
	}
	if _, err := index.part("x0d", 0); !errors.Is(err, ErrCorruptArchive) {
		t.Errorf("part of empty delta stream error = %v", err)
	}
}

func TestReadArchiveIndex_GivenDuplicateOrTruncatedStream_WhenOpened_ThenReportsCorruption(t *testing.T) {
	for _, name := range []string{"xGd", "xG0d", "params"} {
		t.Run(name, func(t *testing.T) {
			data := appendTestFooter(nil, []footerStream{{name, nil}, {"x#####3r", nil}, {name, nil}})
			_, err := readArchiveIndex(bytes.NewReader(data), int64(len(data)))
			if !errors.Is(err, ErrCorruptArchive) || !strings.Contains(err.Error(), "duplicate stream") {
				t.Fatalf("readArchiveIndex() error = %v, want duplicate stream", err)
			}
		})
	}
	truncated := []byte{1, 1, 'x', 'G', 'd', 0, 1, 1, 0, 1, 1}
	data := binary.LittleEndian.AppendUint64(truncated, uint64(len(truncated)))
	if _, err := readArchiveIndex(bytes.NewReader(data), int64(len(data))); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("readArchiveIndex() error = %v, want corruption", err)
	}
}

func BenchmarkReadArchiveIndexGroupStreams(b *testing.B) {
	data := manyGroupStreams()
	reader := bytes.NewReader(data)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := readArchiveIndex(reader, int64(len(data))); err != nil {
			b.Fatal(err)
		}
	}
}

// indexWithParts sets up targeted decoder tests without writing a complete
// archive. Tests of footer validation use appendTestFooter instead.
func indexWithParts(t testing.TB, dataEnd uint64, streams map[string][]archivePart) archiveIndex {
	t.Helper()
	index := archiveIndex{named: make(map[string]partRange), dataEnd: dataEnd}
	for name, parts := range streams {
		r := partRange{start: uint32(len(index.parts)), n: uint32(len(parts))}
		if err := index.addStream([]byte(name), r); err != nil {
			t.Fatal(err)
		}
		index.parts = append(index.parts, parts...)
	}
	if err := index.finish(); err != nil {
		t.Fatal(err)
	}
	return index
}

// A diverse collection has many segment groups, each with a reference and a
// delta stream: a GTDB archive of 496 genomes has 621,321 groups, so over
// 2^20 streams. The footer's own size bounds how many streams and parts it
// can hold; a fixed cap below that rejected valid archives.
func TestReadArchiveIndex_GivenOver2To20GroupStreams_WhenOpened_ThenKeepsThemAll(t *testing.T) {
	const groups = 1<<19 + 1 // two streams each: 2^20 + 2 streams
	streams := make([]footerStream, 0, 2*groups)
	for g := range uint32(groups) {
		streams = append(streams,
			footerStream{segmentStreamName(RawGroups+g, 'r'), []archivePart{{size: 1}}},
			footerStream{segmentStreamName(RawGroups+g, 'd'), []archivePart{{size: 1}}})
	}
	data := appendTestFooter([]byte{0, 0}, streams)
	index, err := readArchiveIndex(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("readArchiveIndex() error = %v, want %d streams read", err, len(streams))
	}
	last := segmentStreamName(RawGroups+groups-1, 'd')
	if part, err := index.part(last, 0); err != nil || part != (archivePart{size: 1}) {
		t.Fatalf("part(%q, 0) = %+v, %v; want the last stream's part", last, part, err)
	}
}

// Without a fixed cap, a footer that claims more streams than its bytes can
// hold must still be rejected, before anything is allocated for the claim.
func TestReadArchiveIndex_GivenStreamCountBeyondFooterSize_WhenOpened_ThenCorruptWithoutAllocatingIt(t *testing.T) {
	claim := appendTestArchiveUint(nil, 1<<40)
	data := binary.LittleEndian.AppendUint64(append(claim, 'x', 'G', 'd', 0), uint64(len(claim)+4))
	reader := bytes.NewReader(data)
	var err error
	allocs := testing.AllocsPerRun(5, func() { _, err = readArchiveIndex(reader, int64(len(data))) })
	if !errors.Is(err, ErrCorruptArchive) || !strings.Contains(err.Error(), "invalid stream count") {
		t.Fatalf("readArchiveIndex() error = %v, want invalid stream count", err)
	}
	if allocs > 8 {
		t.Fatalf("allocations = %.0f, want a few for the footer alone", allocs)
	}
}
