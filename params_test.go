package agc_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/martinghunt/go-agc"
)

func TestParams_GivenArchives_WhenRequested_ThenReturnsStoredValuesLazily(t *testing.T) {
	for _, tt := range []struct {
		name string
		data []byte
		want agc.Params
	}{
		{"toy", toyArchive(t), agc.Params{K: 31, MinMatchLen: 20, PackCardinality: 50, SegmentSize: 60000}},
		{"generated", generatedV3ContigArchive(t), agc.Params{K: 31, MinMatchLen: 20, PackCardinality: 2, SegmentSize: 60000}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &countingReaderAt{r: bytes.NewReader(tt.data)}
			a, err := agc.OpenReaderAt(r, int64(len(tt.data)))
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			before := r.bytesRead
			got, err := a.Params()
			if err != nil || got != tt.want {
				t.Fatalf("Params() = %+v, %v; want %+v", got, err, tt.want)
			}
			after := r.bytesRead
			if after <= before {
				t.Fatal("first Params did not read parameters")
			}
			got, err = a.Params()
			if err != nil || got != tt.want || r.bytesRead != after {
				t.Fatalf("cached Params() = %+v, %v; bytes read %d", got, err, r.bytesRead-after)
			}
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Params(); !errors.Is(err, agc.ErrClosed) {
				t.Fatalf("closed Params: %v", err)
			}
		})
	}
}

func TestParams_GivenInvalidParameters_WhenRequested_ThenReportsCorruption(t *testing.T) {
	original := []byte{31, 0, 0, 0, 20, 0, 0, 0, 2, 0, 0, 0, 0x60, 0xea, 0, 0}
	for _, tt := range []struct {
		name   string
		mutate func([]byte)
	}{
		{"zero cardinality", func(p []byte) { binary.LittleEndian.PutUint32(p[8:], 0) }},
		{"zero minimum match", func(p []byte) { binary.LittleEndian.PutUint32(p[4:], 0) }},
		{"segment length overflow", func(p []byte) { binary.LittleEndian.PutUint32(p[12:], ^uint32(0)) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := generatedV3ContigArchive(t)
			replacement := bytes.Clone(original)
			tt.mutate(replacement)
			if !bytes.Contains(data, original) {
				t.Fatal("fixture parameters missing")
			}
			data = bytes.Replace(data, original, replacement, 1)
			a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			for i := 0; i < 2; i++ {
				if _, err := a.Params(); !errors.Is(err, agc.ErrCorruptArchive) {
					t.Fatalf("Params() error = %v", err)
				}
			}
		})
	}
	t.Run("missing stream", func(t *testing.T) {
		data := generatedV3ContigArchive(t)
		data = bytes.Replace(data, []byte("params\x00"), []byte("paramX\x00"), 1)
		a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		if _, err := a.Params(); !errors.Is(err, agc.ErrCorruptArchive) {
			t.Fatalf("Params() error = %v", err)
		}
	})
}

func BenchmarkParamsToyArchive(b *testing.B) {
	data := toyArchive(b)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Params(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.Params(); err != nil {
			b.Fatal(err)
		}
	}
}
