package agc

import (
	"bytes"
	"errors"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestWalkDecoders_GivenValidAndMalformedFrames_WhenReused_ThenKeepsLimitsAndRecovers(t *testing.T) {
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	frame := enc.EncodeAll([]byte("ACGT"), nil)
	d := &walkDecoders{}
	defer d.Close()
	for _, limit := range []uint64{maxContigBatchSize, maxDetailsBatchSize} {
		got, err := d.decode(frame, 4, limit)
		if err != nil || !bytes.Equal(got, []byte("ACGT")) {
			t.Fatalf("decode %d: %q, %v", limit, got, err)
		}
		for _, bad := range []struct {
			frame []byte
			size  uint64
		}{{[]byte("bad"), 4}, {frame[:len(frame)-1], 4}, {frame, 3}, {frame, 5}, {frame, 0}, {frame, limit + 1}} {
			if _, err := d.decode(bad.frame, bad.size, limit); !errors.Is(err, ErrCorruptArchive) {
				t.Fatalf("limit %d size %d: %v", limit, bad.size, err)
			}
		}
		got, err = d.decode(frame, 4, limit)
		if err != nil || !bytes.Equal(got, []byte("ACGT")) {
			t.Fatalf("after malformed frame: %q %v", got, err)
		}
	}
}
