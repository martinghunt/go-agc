package agc

import (
	"fmt"
	"math"
	"slices"
)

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
	return a.appendContigWindowLocked(nil, a.contigDetails[withinBatch][contigID], a.contigBatch[withinBatch][contigID], start, end)
}

// AppendContigWindowFromSegments appends the zero-based, half-open interval [start, end)
// from ordered segment descriptors previously obtained from this archive with
// WalkCollection. It uses those descriptors without reading collection batches.
// Window coordinates and overlaps follow ContigWindowByID. The supplied
// destination can be reused after the caller has consumed the returned bases.
// It is safe for concurrent calls with immutable descriptor slices.
func (a *Archive) AppendContigWindowFromSegments(dst []byte, descriptors []SegmentDescriptor, start, end uint64) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil, ErrClosed
	}
	if err := a.loadParams(); err != nil {
		return nil, err
	}
	return a.appendContigWindowLocked(dst, descriptors, "", start, end)
}

func (a *Archive) appendContigWindowLocked(dst []byte, descriptors []SegmentDescriptor, name string, start, end uint64) ([]byte, error) {
	if start > end || end-start > maxSequenceBlockSize || end-start > uint64(math.MaxInt-len(dst)) {
		return nil, fmt.Errorf("agc: invalid contig window [%d,%d)", start, end)
	}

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
		if length > math.MaxUint64-offset {
			return nil, fmt.Errorf("%w: contig length overflow", ErrCorruptArchive)
		}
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
		return dst, nil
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
	length := int(end - start)
	result := slices.Grow(dst, length)[:len(dst)+length]
	appended := result[len(dst):]
	decoder := segmentDecoder{archive: a}
	const cacheBytes = 32 << 20
	if a.windowSegmentCache == nil {
		a.windowSegmentCache = newBoundedCache[[2]uint32, []byte](cacheBytes)
	}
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
			key := [2]uint32{descriptor.Group, descriptor.InGroup}
			segment, ok := a.windowSegmentCache.get(key)
			var err error
			if !ok {
				segment, err = decoder.decodeWindowSegment(descriptor)
				if cost := cap(segment) + 64; err == nil && descriptor.Group >= rawSegmentGroups && descriptor.InGroup != 0 && cost <= cacheBytes {
					a.windowSegmentCache.put(key, segment, cost)
				}
			} else if len(segment) != int(descriptor.Length) {
				err = fmt.Errorf("%w: segment length %d, want %d", ErrCorruptArchive, len(segment), descriptor.Length)
			}
			if err != nil {
				if name != "" {
					return nil, fmt.Errorf("decode %s segment %d: %w", name, i, err)
				}
				return nil, fmt.Errorf("decode segment %d: %w", i, err)
			}
			lo, hi := skip+from-offset, skip+to-offset
			dst := appended[from-start : to-start]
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
	for _, code := range appended {
		if int(code) >= len(nucleotideAlphabet) {
			return nil, fmt.Errorf("%w: invalid nucleotide code %d", ErrCorruptArchive, code)
		}
	}
	return result, nil
}

// A window copies the requested interval before another segment is read,
// so raw and reference members can borrow directly from their caches here.
func (d *segmentDecoder) decodeWindowSegment(descriptor SegmentDescriptor) ([]byte, error) {
	group, member := descriptor.Group, descriptor.InGroup
	var sequence []byte
	var err error
	switch {
	case group < rawSegmentGroups:
		cardinality := d.archive.batchSize
		pack, err := d.loadPack(group, int(member/cardinality))
		if err != nil {
			return nil, err
		}
		slot := int(member % cardinality)
		if slot >= len(pack) {
			return nil, fmt.Errorf("%w: sequence %d missing from segment pack", ErrCorruptArchive, slot)
		}
		sequence = pack[slot]
	case member == 0:
		sequence, err = d.reference(group)
	default:
		return d.decode(descriptor)
	}
	if err == nil && len(sequence) != int(descriptor.Length) {
		err = fmt.Errorf("%w: segment length %d, want %d", ErrCorruptArchive, len(sequence), descriptor.Length)
	}
	return sequence, err
}
