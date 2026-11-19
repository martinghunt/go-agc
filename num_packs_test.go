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

type packCountStream struct {
	name  string
	parts int
}

func packCountFixture(tb testing.TB, streams []packCountStream) []byte {
	tb.Helper()
	data := generatedV3Archive(tb, 0, []string{"ref"})
	tail := len(data) - 8
	size := int(binary.LittleEndian.Uint64(data[tail:]))
	start := tail - size
	footer := append([]byte(nil), data[start:tail]...)
	if footer[0] != 1 || footer[1] != 2 || len(streams) > 250 {
		tb.Fatal("unexpected fixture footer")
	}
	footer[1] += byte(len(streams))
	for _, stream := range streams {
		footer = appendCString(footer, stream.name)
		footer = appendArchiveUint(footer, uint64(stream.parts))
		footer = appendArchiveUint(footer, 0)
		for i := 0; i < stream.parts; i++ {
			footer = appendArchiveUint(footer, 0)
			footer = appendArchiveUint(footer, 0)
		}
	}
	out := append(append([]byte(nil), data[:start]...), footer...)
	return binary.LittleEndian.AppendUint64(out, uint64(len(footer)))
}
func TestNumPacks_GivenFooterStreams_WhenCounted_ThenReportsDeltaPartsWithoutReadingData(t *testing.T) {
	data := packCountFixture(t, []packCountStream{{"x0d", 0}, {"xGr", 1}, {"xHd", 3}, {"xH0d", 7}, {"x#####3d", 2}})
	r := &countingReaderAt{r: bytes.NewReader(data)}
	a, err := agc.OpenReaderAt(r, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	before := r.bytesRead
	for _, tt := range []struct {
		group uint32
		want  int
	}{{0, 0}, {16, 0}, {17, 3}, {18, 0}, {math.MaxUint32, 2}} {
		got, err := a.NumPacks(tt.group)
		if err != nil || got != tt.want {
			t.Errorf("NumPacks(%d)=%d,%v want %d", tt.group, got, err, tt.want)
		}
	}
	if r.bytesRead != before {
		t.Fatal("NumPacks performed additional reads")
	}
	a.Close()
	if _, err := a.NumPacks(17); !errors.Is(err, agc.ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
func TestNumPacks_GivenConcurrentCallsAndClose_WhenCounted_ThenReturnsCountOrClosed(t *testing.T) {
	data := packCountFixture(t, []packCountStream{{"xHd", 3}})
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 8)
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			for j := 0; j < 50; j++ {
				n, err := a.NumPacks(17)
				if j == 0 {
					started <- struct{}{}
				}
				if errors.Is(err, agc.ErrClosed) {
					done <- nil
					return
				}
				if err != nil || n != 3 {
					done <- fmt.Errorf("count=%d error=%v", n, err)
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
func BenchmarkNumPacksGeneratedFixture(b *testing.B) {
	a := referenceFixtureArchive(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.NumPacks(17); err != nil {
			b.Fatal(err)
		}
	}
}

func TestNumPacks_GivenInvalidDeltaStreamPartIndex_WhenOpened_ThenReportsCorruption(t *testing.T) {
	data := packCountFixture(t, []packCountStream{{"xHd", 1}})
	data[len(data)-10] = 9
	_, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if !errors.Is(err, agc.ErrCorruptArchive) {
		t.Fatalf("invalid footer error=%v", err)
	}
}
