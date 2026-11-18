package agc

import (
	"bytes"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func packTestArchive(b *segmentArchiveBuilder) *Archive {
	a := b.archive()
	a.paramsLoaded = true
	return a
}
func TestPack_GivenRawAndDeltaPacks_WhenRead_ThenReturnsTerminatedMembers(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 3, 3)
	b.addPlain("x0d", []byte{0, 1, 255, 2, 255})
	b.addCompressed("xGd", []byte{'A', 255, '0', '.', 255, 0}, 5)
	a := packTestArchive(b)
	for _, tt := range []struct {
		group uint32
		want  [][]byte
	}{{0, [][]byte{{0, 1}, {2}}}, {16, [][]byte{{'A'}, {'0', '.'}}}} {
		got, err := a.Pack(tt.group, 0)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Fatalf("Pack(%d)=%v %v want %v", tt.group, got, err, tt.want)
		}
	}
}
func TestPack_GivenReturnedMembers_WhenModifiedOrRetained_ThenAreIndependentOfArchive(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 3, 3)
	b.addPlain("x0d", []byte{1, 255, 2, 255})
	a := packTestArchive(b)
	d := segmentDecoder{archive: a}
	cached, err := d.loadPack(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.Pack(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cap(got[0]) != len(got[0]) {
		t.Fatal("member can append into next member")
	}
	got[0][0] = 9
	appended := append(got[0], 8)
	if got[1][0] != 2 || cached[0][0] != 1 || len(appended) != 2 {
		t.Fatal("member or cache mutated")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if got[0][0] != 9 {
		t.Fatal("retained data changed")
	}
}
func TestPack_GivenMalformedPack_WhenRead_ThenReturnsCorruptArchive(t *testing.T) {
	for _, tt := range []struct {
		name string
		data []byte
		meta uint64
	}{{"unterminated", []byte{1, 255, 2}, 0}, {"no terminator", []byte{1, 2}, 0}, {"too many members", []byte{255, 255, 255, 255}, 0}, {"bad marker", []byte{1, 2, 9}, 2}, {"bad frame", []byte{1, 2, 0}, 2}, {"excess size", []byte{1, 0}, maxSequenceBlockSize + 1}} {
		t.Run(tt.name, func(t *testing.T) {
			b := newSegmentArchiveBuilder(t, 3, 3)
			b.addPart("x0d", tt.data, tt.meta)
			a := packTestArchive(b)
			if _, err := a.Pack(0, 0); !errors.Is(err, ErrCorruptArchive) {
				t.Fatalf("Pack error %v", err)
			}
		})
	}
	b := newSegmentArchiveBuilder(t, 3, 3)
	b.addPlain("x0d", []byte{1, 255})
	a := packTestArchive(b)
	a.r = bytes.NewReader(b.data[:len(b.data)-1])
	if _, err := a.Pack(0, 0); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("truncated: %v", err)
	}
}
func TestPack_GivenEmptyMemberMissingPackAndClose_WhenRead_ThenRespectsContract(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 3, 3)
	b.addPlain("x0d", []byte{255})
	a := packTestArchive(b)
	p, err := a.Pack(0, 0)
	if err != nil || len(p) != 1 || len(p[0]) != 0 {
		t.Fatalf("empty member %v %v", p, err)
	}
	if _, err := a.Pack(0, -1); err == nil || errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("negative index: %v", err)
	}
	if _, err := a.Pack(0, 1); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("missing: %v", err)
	}
	a.Close()
	if _, err := a.Pack(0, 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
func TestPack_GivenConcurrentReadsAndClose_WhenRead_ThenIndependentOrClosed(t *testing.T) {
	b := newSegmentArchiveBuilder(t, 3, 3)
	b.addPlain("x0d", []byte{1, 255, 2, 255})
	a := packTestArchive(b)
	var wg sync.WaitGroup
	started := make(chan struct{}, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				p, err := a.Pack(0, 0)
				if j == 0 {
					started <- struct{}{}
				}
				if errors.Is(err, ErrClosed) {
					return
				}
				if err != nil || len(p) != 2 || p[0][0] != 1 {
					t.Errorf("Pack %v %v", p, err)
					return
				}
				p[0][0] = 9
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-started
	}
	a.Close()
	wg.Wait()
}
func FuzzPack(f *testing.F) {
	f.Add([]byte{1, 255, 2, 255}, uint8(0))
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		f.Fatal(err)
	}
	frame := encoder.EncodeAll([]byte{1, 255}, nil)
	encoder.Close()
	f.Add(append(frame, 0), uint8(2))
	f.Fuzz(func(t *testing.T, data []byte, meta uint8) {
		if len(data) > 4096 {
			return
		}
		b := newSegmentArchiveBuilder(t, 3, 3)
		b.addPart("x0d", data, uint64(meta))
		_, _ = packTestArchive(b).Pack(0, 0)
	})
}
