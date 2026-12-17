package agc

import "fmt"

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
	return a.index.groupParts(group, 'd'), nil
}

// PackLocation calculates the pack and slot for a group member using the
// archive's pack cardinality. Raw group member IDs start at pack zero, slot
// zero. In a reference-based group, member zero is the reference, so inPack
// is false; member one starts at pack zero, slot zero.
//
// This is arithmetic only: a successful result does not establish that the
// group, pack or member exists. It returns ErrClosed after Close and wraps
// ErrCorruptArchive for invalid parameters. A location too large for the host's
// int type returns an error. PackLocation is safe for concurrent use.
func (a *Archive) PackLocation(group, member uint32) (pack, slot int, inPack bool, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return 0, 0, false, ErrClosed
	}
	if err := a.loadParams(); err != nil {
		return 0, 0, false, err
	}
	return packLocation(group, member, a.batchSize, uint64(^uint(0)>>1))
}

func packLocation(group, member, cardinality uint32, maxInt uint64) (int, int, bool, error) {
	if cardinality == 0 {
		return 0, 0, false, fmt.Errorf("%w: zero pack cardinality", ErrCorruptArchive)
	}
	if group >= RawGroups {
		if member == 0 {
			return 0, 0, false, nil
		}
		member--
	}
	pack, slot := uint64(member/cardinality), uint64(member%cardinality)
	if pack > maxInt || slot > maxInt {
		return 0, 0, false, fmt.Errorf("agc: pack location exceeds host int")
	}
	return int(pack), int(slot), true, nil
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
		for _, stream := range a.index.groups {
			if n := len(a.groups); n == 0 || a.groups[n-1] != stream.group {
				a.groups = append(a.groups, stream.group)
			}
		}
		a.groupsLoaded = true
	}
	return append([]uint32(nil), a.groups...), nil
}
