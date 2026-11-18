package agc

import (
	"bytes"
	"errors"
	"testing"
)

func TestReference_GivenRepeatedCompressedReads_WhenRetrieved_ThenReusesAndClosesDecoder(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 2, 3)
	b.addCompressed("xGr", []byte{0, 1, 2, 3, 0}, 4)
	a := b.archive()
	first, err := a.Reference(16)
	if err != nil {
		t.Fatal(err)
	}
	d := a.referenceDecoder
	if d == nil {
		t.Fatal("decoder not retained")
	}
	second, err := a.Reference(16)
	if err != nil || a.referenceDecoder != d || !bytes.Equal(first, second) {
		t.Fatalf("reuse: %v %v", second, err)
	}
	first[0] = 9
	if second[0] != 0 {
		t.Fatal("buffers alias")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if a.referenceDecoder != nil {
		t.Fatal("decoder retained after close")
	}
}
func TestReference_GivenCorruptCompressedReference_WhenRetrieved_ThenDiscardsDecoder(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 2, 3)
	b.addCompressed("xGr", []byte{0, 1, 2, 3, 0}, 4)
	b.addPart("xHr", []byte{1, 2, 3, 0}, 4)
	a := b.archive()
	if _, err := a.Reference(16); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Reference(17); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("error: %v", err)
	}
	if a.referenceDecoder != nil {
		t.Fatal("decoder retained after malformed input")
	}
	if got, err := a.Reference(16); err != nil || len(got) != 4 {
		t.Fatalf("following valid reference: %v %v", got, err)
	}
}
func TestReference_GivenLargeReference_WhenRetrieved_ThenDoesNotRetainDecoder(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 2, 3)
	b.addCompressed("xHr", []byte{0, 1, 2, 3, 0}, 4)
	data := make([]byte, referenceDecoderRetentionLimit+1)
	b.addCompressed("xGr", append(data, 0), uint64(len(data)))
	a := b.archive()
	if _, err := a.Reference(17); err != nil || a.referenceDecoder == nil {
		t.Fatalf("warm decoder: %v", err)
	}
	if got, err := a.Reference(16); err != nil || len(got) != len(data) {
		t.Fatalf("reference size %d error %v", len(got), err)
	}
	if a.referenceDecoder != nil {
		t.Fatal("large reference decoder retained")
	}
}
