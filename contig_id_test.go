package agc_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	agc "github.com/martinghunt/go-agc"
)

func TestContigByID_GivenWalkedToyArchive_WhenRetrieved_ThenMatchesNamedContigs(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	count := 0
	err = a.WalkCollection(func(c agc.CollectionContig) error {
		got, err := a.ContigByID(c.SampleID, c.ContigID)
		if err != nil {
			return err
		}
		want, err := a.Contig(c.Sample, c.Name)
		if err != nil {
			return err
		}
		if got.Sample != c.Sample || got.Name != c.Name || !bytes.Equal(got.Sequence, want.Sequence) {
			t.Errorf("ContigByID(%d,%d) = %+v, want %+v", c.SampleID, c.ContigID, got, want)
		}
		count++
		return nil
	})
	if err != nil || count == 0 {
		t.Fatalf("WalkCollection() error = %v, count = %d", err, count)
	}
}

func TestContigByID_GivenInvalidIDsOrClosedArchive_WhenRetrieved_ThenReturnsTypedErrors(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		sample, contig int
		want           error
	}{{-1, 0, agc.ErrSampleNotFound}, {999, 0, agc.ErrSampleNotFound}, {0, -1, agc.ErrContigNotFound}, {0, 999, agc.ErrContigNotFound}} {
		if _, err := a.ContigByID(tt.sample, tt.contig); !errors.Is(err, tt.want) {
			t.Errorf("ContigByID(%d,%d) error = %v, want %v", tt.sample, tt.contig, err, tt.want)
		}
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ContigByID(0, 0); !errors.Is(err, agc.ErrClosed) {
		t.Errorf("ContigByID() error = %v, want ErrClosed", err)
	}
}

func TestContigByID_GivenConcurrentReaders_WhenRetrieved_ThenReturnsIndependentSequences(t *testing.T) {
	data := toyArchive(t)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			contig, err := a.ContigByID(0, 0)
			if err != nil || string(contig.Sequence) != "AGCTAGCTAGCTAGCT" {
				t.Errorf("ContigByID() = %q, error = %v", contig.Sequence, err)
			}
			if len(contig.Sequence) > 0 {
				contig.Sequence[0] = 'N'
			}
		}()
	}
	wg.Wait()
	contig, err := a.ContigByID(0, 0)
	if err != nil || string(contig.Sequence) != "AGCTAGCTAGCTAGCT" {
		t.Errorf("ContigByID() after mutations = %q, error = %v", contig.Sequence, err)
	}
}

func TestContigByID_GivenDuplicateShortNames_WhenRetrieved_ThenKeepsContigsSeparate(t *testing.T) {
	agcExe := referenceAGC(t)
	dir := t.TempDir()
	ref := filepath.Join(dir, "ref.fa")
	first := strings.Repeat("ACGT", 100)
	second := strings.Repeat("TGCA", 100)
	if err := os.WriteFile(ref, []byte(">dup first\n"+first+"\n>dup second\n"+second+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "duplicate.agc")
	if out, err := exec.Command(agcExe, "create", "-k", "17", "-l", "15", "-s", "100", "-t", "1", "-o", path, ref).CombinedOutput(); err != nil {
		t.Fatalf("agc create: %v: %s", err, out)
	}
	a, err := agc.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var got []agc.Contig
	err = a.WalkCollection(func(c agc.CollectionContig) error {
		v, err := a.ContigByID(c.SampleID, c.ContigID)
		if err == nil {
			got = append(got, v)
		}
		return err
	})
	if err != nil || len(got) != 2 {
		t.Fatalf("WalkCollection() error = %v, count = %d; want two contigs", err, len(got))
	}
	if got[0].Name != "dup first" || got[1].Name != "dup second" || string(got[0].Sequence) != first || string(got[1].Sequence) != second {
		t.Errorf("ContigByID() did not preserve duplicate short-name contigs")
	}
}

func BenchmarkContigByIDToy(b *testing.B) {
	data := toyArchive(b)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.ContigByID(0, 0); err != nil {
			b.Fatal(err)
		}
	}
}
