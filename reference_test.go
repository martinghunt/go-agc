package agc

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestReference_GivenStoredReference_WhenRetrieved_ThenReturnsOwnedNumericCodesAndKeepsContigCache(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 2, 3)
	b.addPlain("xGr", []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15})
	a := b.archive()
	d := segmentDecoder{archive: a}
	cached, err := d.reference(16)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.Reference(16)
	if err != nil || !bytes.Equal(got, cached) {
		t.Fatalf("Reference = %v, %v", got, err)
	}
	got[0] = 99
	again, err := a.Reference(16)
	if err != nil || again[0] != 0 || cached[0] != 0 {
		t.Fatalf("ownership: %v %v cached %v", again, err, cached)
	}
	if len(a.referenceCache.entries) != 1 {
		t.Fatal("existing contig cache changed")
	}
}

func TestReference_GivenRawMissingAndClosedGroups_WhenRetrieved_ThenReturnsTypedErrors(t *testing.T) {
	a := newSegmentArchiveBuilder(t, 2, 3).archive()
	for _, group := range []uint32{0, 15} {
		if _, err := a.Reference(group); !errors.Is(err, ErrNoReference) {
			t.Fatalf("raw %d: %v", group, err)
		}
	}
	if _, err := a.Reference(16); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("missing: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	for _, group := range []uint32{0, 16} {
		if _, err := a.Reference(group); !errors.Is(err, ErrClosed) {
			t.Fatalf("closed: %v", err)
		}
	}
}

func TestReference_GivenMalformedReference_WhenRetrieved_ThenReportsCorruption(t *testing.T) {
	for _, tt := range []struct {
		name string
		part []byte
		size uint64
	}{
		{"empty compressed", []byte{0}, 4}, {"invalid zstd", []byte{1, 2, 3, 0}, 4}, {"invalid marker", []byte{1, 2, 3, 9}, 4}, {"too large", []byte{0, 0}, maxSequenceBlockSize + 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := newSegmentArchiveBuilder(t, 2, 3)
			b.addPart("xGr", tt.part, tt.size)
			a := b.archive()
			if _, err := a.Reference(16); !errors.Is(err, ErrCorruptArchive) {
				t.Fatalf("error %v", err)
			}
		})
	}
	b := newSegmentArchiveBuilder(t, 2, 3)
	b.addCompressed("xGr", []byte{27, 0, 0x40, 1}, 5)
	if _, err := b.archive().Reference(16); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("tuple mismatch: %v", err)
	}
	b = newSegmentArchiveBuilder(t, 2, 3)
	b.addPlain("xGr", []byte{0, 1, 2, 3})
	a := b.archive()
	a.r = bytes.NewReader(b.data[:len(b.data)-1])
	if _, err := a.Reference(16); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("truncated read: %v", err)
	}
}

func TestReference_GivenTuplePackedReference_WhenRetrieved_ThenExpandsCodes(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 2, 3)
	b.addCompressed("xGr", []byte{27, 0, 0x40, 1}, 4)
	got, err := b.archive().Reference(16)
	if err != nil || !bytes.Equal(got, []byte{0, 1, 2, 3}) {
		t.Fatalf("Reference = %v, %v", got, err)
	}
}

func TestReference_GivenConcurrentCallsAndClose_WhenRetrieved_ThenIndependentOrClosed(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 2, 3)
	b.addPlain("xGr", []byte{0, 1, 2, 3})
	a := b.archive()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				got, err := a.Reference(16)
				if errors.Is(err, ErrClosed) {
					return
				}
				if err != nil || !bytes.Equal(got, []byte{0, 1, 2, 3}) {
					t.Errorf("Reference %v %v", got, err)
					return
				}
				got[0] = 9
			}
		}()
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}

func FuzzReference(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3}, uint8(0))
	f.Add([]byte{1, 2, 3, 0}, uint8(4))
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		f.Fatal(err)
	}
	frame := encoder.EncodeAll([]byte{0, 1, 2, 3}, nil)
	encoder.Close()
	f.Add(append(frame, 0), uint8(4))
	f.Fuzz(func(t *testing.T, p []byte, n uint8) {
		if len(p) > 4096 {
			return
		}
		b := newSegmentArchiveBuilder(t, 2, 3)
		b.addPart("xGr", p, uint64(n))
		_, _ = b.archive().Reference(16)
	})
}
