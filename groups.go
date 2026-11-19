package agc

import (
	"math"
	"sort"
	"strings"
)

const segmentStreamDigits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz_#"

// NumPacks returns the number of parts in the group's delta stream. It returns
// zero for an absent or empty delta stream, so zero does not establish whether
// the group exists. It reads no pack data, is safe for concurrent use, and
// returns ErrClosed after Close.
func (a *Archive) NumPacks(group uint32) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return 0, ErrClosed
	}
	return len(a.index.streams[segmentStreamName(group, 'd')].parts), nil
}

// Groups returns the sorted, distinct IDs of groups with canonical reference
// or delta stream names, including streams with no parts. It reads no sequence
// data. Stream names that match the canonical format are treated as group
// streams. The caller owns the returned slice. Groups returns ErrClosed after
// Close and is safe for concurrent use.
func (a *Archive) Groups() ([]uint32, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil, ErrClosed
	}
	if !a.groupsLoaded {
		var groups []uint32
		for name := range a.index.streams {
			if id, ok := parseCanonicalGroupStream(name); ok {
				groups = append(groups, id)
			}
		}
		sort.Slice(groups, func(i, j int) bool { return groups[i] < groups[j] })
		unique := 0
		for _, group := range groups {
			if unique == 0 || groups[unique-1] != group {
				groups[unique] = group
				unique++
			}
		}
		a.groups = groups[:unique]
		a.groupsLoaded = true
	}
	return append([]uint32(nil), a.groups...), nil
}

// Group IDs use least-significant digit first in AGC's 64-symbol alphabet.
func parseCanonicalGroupStream(name string) (uint32, bool) {
	if len(name) < 3 || len(name) > 8 || name[0] != 'x' || (name[len(name)-1] != 'r' && name[len(name)-1] != 'd') {
		return 0, false
	}
	encoded := name[1 : len(name)-1]
	if len(encoded) > 1 && encoded[len(encoded)-1] == '0' {
		return 0, false
	}
	var value uint64
	for i := len(encoded) - 1; i >= 0; i-- {
		digit := strings.IndexByte(segmentStreamDigits, encoded[i])
		if digit < 0 {
			return 0, false
		}
		value = value*64 + uint64(digit)
	}
	if value > math.MaxUint32 {
		return 0, false
	}
	return uint32(value), true
}
