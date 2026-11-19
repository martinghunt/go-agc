package agc_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/martinghunt/go-agc"
)

func TestPackLocation_GivenRawAndReferenceMembers_WhenLocated_ThenUsesPackCardinality(t *testing.T) {
	data := generatedV3ContigArchive(t)
	r := &countingReaderAt{r: bytes.NewReader(data)}
	a, err := agc.OpenReaderAt(r, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Params(); err != nil {
		t.Fatal(err)
	}
	before := r.bytesRead
	for _, tt := range []struct {
		group, member uint32
		pack, slot    int
		inPack        bool
	}{{0, 0, 0, 0, true}, {0, 1, 0, 1, true}, {15, 2, 1, 0, true}, {16, 0, 0, 0, false}, {16, 1, 0, 0, true}, {16, 2, 0, 1, true}, {16, 3, 1, 0, true}, {math.MaxUint32, 7, 3, 0, true}} {
		pack, slot, ok, err := a.PackLocation(tt.group, tt.member)
		if err != nil || pack != tt.pack || slot != tt.slot || ok != tt.inPack {
			t.Errorf("PackLocation(%d,%d)=%d,%d,%v,%v", tt.group, tt.member, pack, slot, ok, err)
		}
	}
	if r.bytesRead != before {
		t.Fatalf("mapping read %d bytes", r.bytesRead-before)
	}
	// Group 17 has no delta stream in this fixture; arithmetic still returns a location.
	pack, slot, ok, err := a.PackLocation(17, 3)
	if err != nil || !ok || pack != 1 || slot != 0 {
		t.Fatalf("missing member mapping: %d %d %v %v", pack, slot, ok, err)
	}
	if _, err := a.Pack(17, pack); !errors.Is(err, agc.ErrCorruptArchive) {
		t.Fatalf("missing pack: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := a.PackLocation(16, 0); !errors.Is(err, agc.ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
func TestPackLocation_GivenInvalidParams_WhenLocated_ThenReportsCorruption(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func([]byte) []byte
	}{{"missing", func(d []byte) []byte { return bytes.Replace(d, []byte("params\x00"), []byte("paramX\x00"), 1) }}, {"zero cardinality", func(d []byte) []byte {
		old := []byte{31, 0, 0, 0, 20, 0, 0, 0, 2, 0, 0, 0}
		out := bytes.Clone(old)
		binary.LittleEndian.PutUint32(out[8:], 0)
		return bytes.Replace(d, old, out, 1)
	}}} {
		t.Run(tt.name, func(t *testing.T) {
			data := tt.mutate(generatedV3ContigArchive(t))
			a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			for _, member := range []uint32{0, 1} {
				if _, _, _, err := a.PackLocation(16, member); !errors.Is(err, agc.ErrCorruptArchive) {
					t.Fatalf("member %d: %v", member, err)
				}
			}
		})
	}
}
func TestPackLocation_GivenLargeMember_WhenLocated_ThenChecksHostInt(t *testing.T) {
	data := generatedV3ContigArchive(t)
	old := []byte{31, 0, 0, 0, 20, 0, 0, 0, 2, 0, 0, 0}
	replacement := bytes.Clone(old)
	binary.LittleEndian.PutUint32(replacement[8:], 1)
	data = bytes.Replace(data, old, replacement, 1)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	pack, slot, ok, err := a.PackLocation(0, math.MaxUint32)
	if uint64(^uint(0)>>1) < math.MaxUint32 {
		if err == nil {
			t.Fatal("expected int overflow")
		}
	} else if err != nil || !ok || uint64(pack) != math.MaxUint32 || slot != 0 {
		t.Fatalf("large member: %d %d %v %v", pack, slot, ok, err)
	}
}
func TestPackLocation_GivenConcurrentCallsAndClose_WhenLocated_ThenReturnsLocationOrClosed(t *testing.T) {
	data := generatedV3ContigArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 8)
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			for j := 0; j < 50; j++ {
				p, s, ok, err := a.PackLocation(16, 3)
				if j == 0 {
					started <- struct{}{}
				}
				if errors.Is(err, agc.ErrClosed) {
					done <- nil
					return
				}
				if err != nil || !ok || p != 1 || s != 0 {
					done <- fmt.Errorf("location %d %d %v %v", p, s, ok, err)
					return
				}
			}
			done <- nil
		}()
	}
	for i := 0; i < 8; i++ {
		<-started
	}
	a.Close()
	for i := 0; i < 8; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}
func BenchmarkPackLocation(b *testing.B) {
	a := referenceFixtureArchive(b)
	if _, err := a.Params(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, _, err := a.PackLocation(17, 5); err != nil {
			b.Fatal(err)
		}
	}
}
