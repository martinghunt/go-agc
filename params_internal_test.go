package agc

import (
	"bytes"
	"errors"
	"testing"
)

func TestParams_GivenTruncatedParameterPart_WhenRequested_ThenReportsCorruption(t *testing.T) {
	for _, tt := range []struct {
		name string
		wire []byte
		size uint64
		end  uint64
	}{
		{"short payload", append([]byte{0}, make([]byte, 15)...), 15, 16},
		{"truncated read", append([]byte{0}, make([]byte, 10)...), 16, 17},
		{"bad metadata", []byte{9}, 16, 17},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &Archive{r: bytes.NewReader(tt.wire), index: archiveIndex{dataEnd: tt.end, streams: map[string]archiveStream{"params": {parts: []archivePart{{size: tt.size}}}}}}
			if _, err := a.Params(); !errors.Is(err, ErrCorruptArchive) {
				t.Fatalf("Params() error = %v", err)
			}
		})
	}
}
