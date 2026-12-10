package agc_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	agc "github.com/martinghunt/go-agc"
)

func TestContigWindowByID_GivenSegmentedContigs_WhenReadingWindows_ThenMatchesFullContigs(t *testing.T) {
	a := referenceFixtureArchive(t)
	params, err := a.Params()
	if err != nil {
		t.Fatal(err)
	}
	var joins, reversed int
	err = a.WalkCollection(func(c agc.CollectionContig) error {
		contig, err := a.ContigByID(c.SampleID, c.ContigID)
		if err != nil {
			return err
		}
		want := make([]byte, len(contig.Sequence))
		for i, base := range contig.Sequence {
			want[i] = byte(strings.IndexByte("ACGTNRYSWKMBDHVU", base))
		}
		check := func(start, end uint64) error {
			got, err := a.ContigWindowByID(c.SampleID, c.ContigID, start, end)
			if err != nil {
				return err
			}
			if !bytes.Equal(got, want[start:end]) {
				return fmt.Errorf("%s[%d:%d] = %v, want %v", c.Name, start, end, got, want[start:end])
			}
			storage := make([]byte, 1, 3+end-start)
			storage[0] = 4
			got, err = a.AppendContigWindowFromSegments(storage, c.Segments, start, end)
			if err != nil || &got[0] != &storage[0] || got[0] != 4 || !bytes.Equal(got[1:], want[start:end]) {
				return fmt.Errorf("window from segments for %s[%d:%d] = %v, %v, want %v", c.Name, start, end, got, err, want[start:end])
			}
			return nil
		}
		var offset uint64
		for i, segment := range c.Segments {
			length := uint64(segment.Length)
			if i > 0 {
				length -= uint64(params.K)
				if offset > 0 && length > 0 {
					joins++
					if err := check(offset-1, offset+1); err != nil {
						return err
					}
				}
			}
			if segment.Reversed {
				reversed++
			}
			if length > 0 {
				middle := offset + length/2
				if err := check(middle, middle+1); err != nil {
					return err
				}
			}
			offset += length
		}
		if err := check(offset, offset); err != nil {
			return err
		}
		return check(0, offset)
	})
	if err != nil {
		t.Fatal(err)
	}
	if joins == 0 || reversed == 0 {
		t.Fatalf("fixture covered %d joins and %d reversed segments", joins, reversed)
	}
}

func TestContigWindowByID_GivenToyArchive_WhenRequested_ThenChecksBoundsAndOwnsResult(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, bounds := range [][2]uint64{{4, 3}, {16, 17}, {17, 17}, {0, ^uint64(0)}} {
		if _, err := a.ContigWindowByID(0, 0, bounds[0], bounds[1]); err == nil {
			t.Errorf("ContigWindowByID bounds %v: expected an error", bounds)
		}
	}
	if _, err := a.ContigWindowByID(-1, 0, 0, 1); !errors.Is(err, agc.ErrSampleNotFound) {
		t.Errorf("invalid sample error = %v, want ErrSampleNotFound", err)
	}
	if _, err := a.ContigWindowByID(0, -1, 0, 1); !errors.Is(err, agc.ErrContigNotFound) {
		t.Errorf("invalid contig error = %v, want ErrContigNotFound", err)
	}
	got, err := a.ContigWindowByID(0, 0, 0, 4)
	if err != nil || !bytes.Equal(got, []byte{0, 2, 1, 3}) {
		t.Fatalf("ContigWindowByID() = %v, error = %v", got, err)
	}
	got[0] = 4
	again, err := a.ContigWindowByID(0, 0, 0, 4)
	if err != nil || !bytes.Equal(again, []byte{0, 2, 1, 3}) {
		t.Fatalf("ContigWindowByID() after mutation = %v, error = %v", again, err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ContigWindowByID(0, 0, 0, 0); !errors.Is(err, agc.ErrClosed) {
		t.Errorf("closed archive error = %v, want ErrClosed", err)
	}
	if got[0] != 4 || again[0] != 0 {
		t.Fatal("previous results changed after close")
	}
}

func BenchmarkContigWindowByIDGenerated(b *testing.B) {
	a := referenceFixtureArchive(b)
	b.Run("window", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := a.ContigWindowByID(0, 0, 100, 400); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("full", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := a.ContigByID(0, 0); err != nil {
				b.Fatal(err)
			}
		}
	})
}
