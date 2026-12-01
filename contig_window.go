package agc

import "fmt"

// ContigWindowByID returns the zero-based, half-open interval [start, end)
// of the contig identified by the sample and contig IDs from WalkCollection.
// It decodes only intersecting segments and keeps the earlier segment's
// bases at overlaps, as ContigByID does. The result contains nucleotide codes
// in ACGTNRYSWKMBDHVU order and is owned by the caller.
//
// Empty intervals within the contig are valid. Reversed or out-of-bounds
// intervals and intervals longer than 1 GiB return an error. Invalid IDs
// return ErrSampleNotFound or ErrContigNotFound, calls after close return
// ErrClosed, and encountered malformed archive data wraps ErrCorruptArchive.
// It is safe for concurrent use.
func (a *Archive) ContigWindowByID(sampleID, contigID int, start, end uint64) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	withinBatch, err := a.loadContigByIDLocked(sampleID, contigID)
	if err != nil {
		return nil, err
	}
	if start > end || end-start > maxSequenceBlockSize {
		return nil, fmt.Errorf("agc: invalid contig window [%d,%d)", start, end)
	}

	descriptors := a.contigDetails[withinBatch][contigID]
	overlap := uint64(a.kmerLength)
	first, last := -1, -1
	var offset, firstOffset uint64
	for i, descriptor := range descriptors {
		length := uint64(descriptor.Length)
		if i > 0 {
			if length < overlap {
				return nil, fmt.Errorf("%w: segment shorter than k-mer overlap", ErrCorruptArchive)
			}
			length -= overlap
		}
		// The descriptor count and each descriptor length are bounded by
		// the collection decoder, so their sum fits in uint64.
		next := offset + length
		if start < end && length != 0 && next > start && offset < end {
			if first < 0 {
				first, firstOffset = i, offset
			}
			last = i
		}
		offset = next
	}
	if end > offset {
		return nil, fmt.Errorf("agc: contig window [%d,%d) exceeds contig length %d", start, end, offset)
	}
	if start == end {
		return nil, nil
	}

	if prefetcher, ok := a.r.(rangePrefetcher); ok {
		intersecting := make([]SegmentDescriptor, 0, last-first+1)
		for i := first; i <= last; i++ {
			if i == 0 || uint64(descriptors[i].Length) > overlap {
				intersecting = append(intersecting, descriptors[i])
			}
		}
		if err := a.prefetchDescriptorsWithLocked(prefetcher, intersecting); err != nil {
			return nil, err
		}
	}
	result := make([]byte, end-start)
	decoder := segmentDecoder{archive: a}
	offset = firstOffset
	for i := first; i <= last; i++ {
		descriptor := descriptors[i]
		var skip uint64
		if i > 0 {
			skip = overlap
		}
		next := offset + uint64(descriptor.Length) - skip
		from, to := max(start, offset), min(end, next)
		if from < to {
			segment, err := decoder.decode(descriptor)
			if err != nil {
				return nil, fmt.Errorf("decode %s segment %d: %w", a.contigBatch[withinBatch][contigID], i, err)
			}
			lo, hi := skip+from-offset, skip+to-offset
			dst := result[from-start : to-start]
			if descriptor.Reversed {
				length := uint64(len(segment))
				copy(dst, segment[length-hi:length-lo])
				reverseComplement(dst)
			} else {
				copy(dst, segment[lo:hi])
			}
		}
		offset = next
	}
	for _, code := range result {
		if int(code) >= len(nucleotideAlphabet) {
			return nil, fmt.Errorf("%w: invalid nucleotide code %d", ErrCorruptArchive, code)
		}
	}
	return result, nil
}
