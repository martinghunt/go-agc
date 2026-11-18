package agc_test

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/martinghunt/go-agc"
)

func TestWalkCollection_GivenToyArchive_WhenWalking_ThenYieldsOwnedEntriesInArchiveOrder(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var entries []agc.CollectionContig
	err = a.WalkCollection(func(c agc.CollectionContig) error {
		if len(c.Segments) == 0 {
			t.Fatal("missing segments")
		}
		if _, err := a.Contigs(c.Sample); err != nil {
			return err
		}
		entries = append(entries, c)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 5 || entries[0].Sample.Name != "ref" || entries[0].Name != "chr1" || entries[0].SampleID != 0 || entries[0].ContigID != 0 || entries[4].Sample.Name != "a" || entries[4].Name != "chr1a" || entries[4].SampleID != 1 || entries[4].ContigID != 0 {
		t.Fatalf("unexpected entries: %+v", entries)
	}
	original := append([]agc.SegmentDescriptor(nil), entries[0].Segments...)
	entries[0].Segments[0].Group = ^uint32(0)
	err = a.WalkCollection(func(c agc.CollectionContig) error {
		if c.SampleID == 0 && c.ContigID == 0 && !reflect.DeepEqual(c.Segments, original) {
			t.Fatalf("mutation affected later walk: %+v", c.Segments)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if entries[0].Segments[0].Group != ^uint32(0) {
		t.Fatal("retained slice changed")
	}
}

func TestWalkCollection_GivenCallbackErrorOrClose_WhenWalking_ThenStops(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	stop := errors.New("stop")
	calls := 0
	err = a.WalkCollection(func(c agc.CollectionContig) error { calls++; return stop })
	if err != stop || calls != 1 {
		t.Fatalf("error %v, calls %d", err, calls)
	}
	calls = 0
	err = a.WalkCollection(func(c agc.CollectionContig) error { calls++; return a.Close() })
	if !errors.Is(err, agc.ErrClosed) || calls != 1 {
		t.Fatalf("error %v, calls %d", err, calls)
	}
	if err := a.WalkCollection(func(agc.CollectionContig) error { return nil }); !errors.Is(err, agc.ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestWalkCollection_GivenMissingDetails_WhenWalking_ThenReportsCorruption(t *testing.T) {
	data := toyArchive(t)
	data = bytes.Replace(data, []byte("collection-details\x00"), []byte("collection-detailX\x00"), 1)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.WalkCollection(func(agc.CollectionContig) error { t.Fatal("unexpected callback"); return nil }); !errors.Is(err, agc.ErrCorruptArchive) {
		t.Fatalf("error %v", err)
	}
}

func BenchmarkWalkCollectionToyArchive(b *testing.B) {
	data := toyArchive(b)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := a.WalkCollection(func(agc.CollectionContig) error { return nil }); err != nil {
			b.Fatal(err)
		}
	}
}

func TestWalkCollection_GivenToyArchive_WhenComparingLengths_ThenMatchesDecodedContigs(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	params, err := a.Params()
	if err != nil {
		t.Fatal(err)
	}
	err = a.WalkCollection(func(c agc.CollectionContig) error {
		decoded, err := a.Contig(c.Sample, c.Name)
		if err != nil {
			return err
		}
		var length uint64
		for i, s := range c.Segments {
			if i > 0 {
				if s.Length < params.K {
					t.Fatalf("short overlap")
				}
				length -= uint64(params.K)
			}
			length += uint64(s.Length)
		}
		if length != uint64(len(decoded.Sequence)) {
			t.Errorf("%s/%s: descriptor length %d, decoded %d", c.Sample.Name, c.Name, length, len(decoded.Sequence))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWalkCollection_GivenConcurrentWalks_WhenMutatingDescriptors_ThenIndependent(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() {
			errs <- a.WalkCollection(func(c agc.CollectionContig) error {
				c.Segments[0].Group = ^uint32(0)
				_, err := a.Contigs(c.Sample)
				return err
			})
		}()
	}
	for i := 0; i < 4; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

func TestWalkCollection_GivenConcurrentCloseDuringCallback_WhenCallbackFinishes_ThenStopsBeforeNext(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	calls := 0
	go func() {
		done <- a.WalkCollection(func(agc.CollectionContig) error { calls++; close(entered); <-release; return nil })
	}()
	<-entered
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; !errors.Is(err, agc.ErrClosed) {
		t.Fatalf("walk returned %v", err)
	}
	if calls != 1 {
		t.Fatalf("callbacks %d", calls)
	}
}
