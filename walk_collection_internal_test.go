package agc

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

type walkReader struct {
	data               []byte
	failStart, failEnd int64
	fail               bool
	reads              [][2]int64
}

func (r *walkReader) ReadAt(p []byte, off int64) (int, error) {
	r.reads = append(r.reads, [2]int64{off, off + int64(len(p))})
	if r.fail && off < r.failEnd && off+int64(len(p)) > r.failStart {
		return 0, io.ErrUnexpectedEOF
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}
func TestWalkCollection_GivenTruncatedDetailsAndSequenceStreams_WhenWalking_ThenChecksDetailsWithoutReadingSequence(t *testing.T) {
	encoded, err := os.ReadFile("testdata/toy_ex.agc.b64")
	if err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	r := &walkReader{data: data}
	a, err := OpenReaderAt(r, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	r.reads = nil
	if err := a.WalkCollection(func(CollectionContig) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for name, stream := range a.index.streams {
		if !strings.HasPrefix(name, "x") {
			continue
		}
		for _, p := range stream.parts {
			for _, read := range r.reads {
				if read[0] < int64(p.offset+p.size+1) && read[1] > int64(p.offset) {
					t.Fatalf("read sequence stream %s", name)
				}
			}
		}
	}
	p := a.index.streams["collection-details"].parts[0]
	r.failStart, r.failEnd, r.fail = int64(p.offset), int64(p.offset+p.size+1), true
	if err := a.WalkCollection(func(CollectionContig) error { t.Fatal("unexpected callback"); return nil }); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("truncated details: %v", err)
	}
}

func TestLoadContigDetails_GivenMalformedDescriptorBlocks_WhenDecoded_ThenReportsCorruption(t *testing.T) {
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	for _, tt := range []struct {
		name               string
		shape, orientation []byte
	}{
		{"invalid orientation", []byte{1, 1, 1}, []byte{2}},
		{"zero segment count", []byte{1, 1, 0}, []byte{0}},
		{"truncated shape", []byte{1, 1}, []byte{0}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			blocks := [][]byte{tt.shape, {0}, {0}, {0}, tt.orientation}
			var header, body []byte
			for _, block := range blocks {
				compressed := encoder.EncodeAll(block, nil)
				if len(compressed) >= 128 {
					t.Fatal("fixture block too large")
				}
				header = append(header, byte(len(block)), byte(len(compressed)))
				body = append(body, compressed...)
			}
			stream := append(header, body...)
			wire := append([]byte{0}, stream...)
			a := &Archive{r: bytes.NewReader(wire), index: archiveIndex{dataEnd: uint64(len(wire)), streams: map[string]archiveStream{"collection-details": {parts: []archivePart{{size: uint64(len(stream))}}}}}, contigBatchID: 0, detailsBatchID: -1, contigBatch: [][]string{{"chr"}}}
			if err := a.loadContigDetails(0); !errors.Is(err, ErrCorruptArchive) {
				t.Fatalf("error %v", err)
			}
		})
	}
}

func TestWalkCollection_GivenMalformedLaterDetailsFrame_WhenWalking_ThenReportsCorruption(t *testing.T) {
	encoded, err := os.ReadFile("testdata/toy_ex.agc.b64")
	if err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	a, err := OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	part := a.index.streams["collection-details"].parts[0]
	offset := int(part.offset)
	metadataLen := int(data[offset])
	start := offset + 1 + metadataLen
	c := byteCursor{data: data[start : start+int(part.size)]}
	var packed [5]uint32
	for i := range packed {
		if _, err := c.collectionUint(); err != nil {
			t.Fatal(err)
		}
		packed[i], err = c.collectionUint()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range packed[:4] {
		c.pos += int(n)
	}
	if packed[4] == 0 {
		t.Fatal("fixture has empty final block")
	}
	data[start+c.pos] ^= 0xff
	if err := a.WalkCollection(func(CollectionContig) error { t.Fatal("unexpected callback"); return nil }); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("malformed final frame: %v", err)
	}
}
