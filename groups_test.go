package agc_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"testing"

	"github.com/martinghunt/go-agc"
)

func groupFixture(t testing.TB, names []string) []byte {
	t.Helper()
	data := generatedV3Archive(t, 0, []string{"ref"})
	tail := len(data) - 8
	n := int(binary.LittleEndian.Uint64(data[tail:]))
	start := tail - n
	footer := append([]byte(nil), data[start:tail]...)
	if footer[0] != 1 || footer[1] != 2 || len(names) > 250 {
		t.Fatal("unexpected fixture footer")
	}
	footer[1] += byte(len(names))
	for _, name := range names {
		footer = appendCString(footer, name)
		footer = appendArchiveUint(footer, 0)
		footer = appendArchiveUint(footer, 0)
	}
	result := append(append([]byte(nil), data[:start]...), footer...)
	return binary.LittleEndian.AppendUint64(result, uint64(len(footer)))
}
func TestGroups_GivenSparseCanonicalAndUnrelatedStreams_WhenListed_ThenReturnsOnlySortedUniqueIDs(t *testing.T) {
	data := groupFixture(t, []string{"x1d", "xGr", "xGd", "x01r", "x#####3d", "xG0r", "x#####4d", "x!r", "xGr-extra", "x", "xx", "x0q", "x0000001d", "unrelated"})
	r := &countingReaderAt{r: bytes.NewReader(data)}
	a, err := agc.OpenReaderAt(r, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	before := r.bytesRead
	got, err := a.Groups()
	want := []uint32{1, 16, 64, math.MaxUint32}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Groups()=%v %v want %v", got, err, want)
	}
	if r.bytesRead != before {
		t.Fatal("Groups read data beyond the footer")
	}
	got[0] = 99
	again, err := a.Groups()
	if err != nil || !reflect.DeepEqual(again, want) {
		t.Fatalf("mutated result: %v %v", again, err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Groups(); !errors.Is(err, agc.ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
func TestGroups_GivenNoGroupStreams_WhenListed_ThenReturnsNoGroups(t *testing.T) {
	data := groupFixture(t, []string{"x0q", "xG0r"})
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	got, err := a.Groups()
	if err != nil || len(got) != 0 {
		t.Fatalf("Groups=%v %v", got, err)
	}
}
func TestGroups_GivenDuplicateStreamNamesOrTruncatedFooter_WhenOpened_ThenReportsCorruption(t *testing.T) {
	for _, tt := range []struct {
		name string
		data []byte
	}{{"duplicate", groupFixture(t, []string{"xGr", "xGr"})}, {"truncated", []byte{1, 2, 3}}} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := agc.OpenReaderAt(bytes.NewReader(tt.data), int64(len(tt.data)))
			if !errors.Is(err, agc.ErrCorruptArchive) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}
func BenchmarkGroupsRealArchive(b *testing.B) {
	path := os.Getenv("GO_AGC_BENCH_ARCHIVE")
	if path == "" {
		b.Skip("set GO_AGC_BENCH_ARCHIVE to an AGC v3 archive")
	}
	a, err := agc.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.Groups(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestGroups_GivenConcurrentCallsAndClose_WhenListed_ThenReturnsIndependentResultsOrClosed(t *testing.T) {
	data := groupFixture(t, []string{"x1d", "xGr", "x01r"})
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 8)
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			for j := 0; j < 25; j++ {
				ids, err := a.Groups()
				if j == 0 {
					started <- struct{}{}
				}
				if errors.Is(err, agc.ErrClosed) {
					done <- nil
					return
				}
				if err != nil || !reflect.DeepEqual(ids, []uint32{1, 16, 64}) {
					done <- fmt.Errorf("groups=%v error=%v", ids, err)
					return
				}
				ids[0] = 99
			}
			done <- nil
		}()
	}
	for i := 0; i < 8; i++ {
		<-started
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}
