package agc

import (
	"math"
	"testing"
)

func TestPackLocation_GivenSmallHostIntLimit_WhenConverted_ThenRejectsOverflow(t *testing.T) {
	for _, tt := range []struct {
		group, member, card uint32
		limit               uint64
		fail                bool
		pack, slot          int
	}{{0, math.MaxUint32, 1, math.MaxInt32, true, 0, 0}, {16, math.MaxUint32, 2, math.MaxInt32, false, math.MaxInt32, 0}, {0, 7, 4, 2, true, 0, 0}, {0, 5, 4, 3, false, 1, 1}} {
		p, s, _, err := packLocation(tt.group, tt.member, tt.card, tt.limit)
		if (err != nil) != tt.fail || (!tt.fail && (p != tt.pack || s != tt.slot)) {
			t.Errorf("%+v: %d %d %v", tt, p, s, err)
		}
	}
}
