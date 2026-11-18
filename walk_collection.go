package agc

import (
	"fmt"

	"github.com/klauspost/compress/zstd"
)

// walkDecoders belong to one walk, and retain the existing distinct limits.
type walkDecoders struct {
	names, details *zstd.Decoder
}

func (d *walkDecoders) decode(packed []byte, rawSize, maxSize uint64) ([]byte, error) {
	if d == nil {
		return decodeZstdBlock(packed, rawSize, maxSize)
	}
	if rawSize == 0 || rawSize > maxSize {
		return nil, fmt.Errorf("%w: invalid decoded size %d", ErrCorruptArchive, rawSize)
	}
	var decoder **zstd.Decoder
	switch maxSize {
	case maxContigBatchSize:
		decoder = &d.names
	case maxDetailsBatchSize:
		decoder = &d.details
	default:
		return nil, fmt.Errorf("agc: invalid walk decoder limit %d", maxSize)
	}
	if *decoder == nil {
		var err error
		*decoder, err = newBoundedZstdDecoder(maxSize)
		if err != nil {
			return nil, fmt.Errorf("agc: initialize zstd decoder: %w", err)
		}
	}
	return decodeZstdBlockWithDecoder(*decoder, packed, rawSize)
}

func (d *walkDecoders) Close() {
	if d.names != nil {
		d.names.Close()
	}
	if d.details != nil {
		d.details.Close()
	}
}

// CollectionContig describes a contig's position and segments in the archive.
type CollectionContig struct {
	// Sample identifies the owning sample.
	Sample Sample
	// SampleID is the zero-based sample position in archive order.
	SampleID int
	// ContigID is the zero-based contig position within the sample.
	ContigID int
	// Name is the full stored contig header.
	Name string
	// Segments describes stored segments in contig order. The caller owns this slice.
	Segments []SegmentDescriptor
}

// WalkCollection visits contigs in sample and contig archive order without
// decoding sequences. It loads one independent metadata batch at a time; slices
// passed to yield may be modified or retained. The callback runs without the
// archive lock and its first non-nil error stops the walk and is returned unchanged.
// The walk checks whether the archive is closed before each callback and batch
// read. A concurrent Close may complete after that check but before the callback
// starts, or while it is running. If a check observes closure, WalkCollection
// returns ErrClosed. A callback error is returned unchanged.
func (a *Archive) WalkCollection(yield func(CollectionContig) error) error {
	if yield == nil {
		return fmt.Errorf("agc: nil WalkCollection callback")
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return ErrClosed
	}
	if a.samples == nil {
		if err := a.loadSamples(); err != nil {
			a.mu.Unlock()
			return err
		}
	}
	if err := a.loadParams(); err != nil {
		a.mu.Unlock()
		return err
	}
	// The parsing state owns its batches and never shares mutable descriptor slices
	// with the archive's lookup cache. Reads are protected by the archive mutex.
	local := Archive{r: a.r, index: a.index, samples: a.samples, batchSize: a.batchSize, kmerLength: a.kmerLength, minMatchLen: a.minMatchLen, segmentSize: a.segmentSize, contigBatchID: -1, detailsBatchID: -1}
	a.mu.Unlock()
	var decoders walkDecoders
	defer decoders.Close()
	for start, batchID := 0, 0; start < len(local.samples); batchID++ {
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			return ErrClosed
		}
		err := local.loadContigBatchWithDecoders(batchID, &decoders)
		if err == nil {
			err = local.loadContigDetailsWithDecoders(batchID, &decoders)
		}
		a.mu.Unlock()
		if err != nil {
			return err
		}
		for i, names := range local.contigBatch {
			for j, name := range names {
				a.mu.Lock()
				closed := a.closed
				a.mu.Unlock()
				if closed {
					return ErrClosed
				}
				c := CollectionContig{Sample: local.samples[start+i], SampleID: start + i, ContigID: j, Name: name, Segments: local.contigDetails[i][j]}
				if err := yield(c); err != nil {
					return err
				}
			}
		}
		start += len(local.contigBatch)
	}
	return nil
}
