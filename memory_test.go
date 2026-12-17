package agc

import (
	"slices"
	"testing"
)

func TestArchive_GivenFooterIndex_WhenEstimatingMemory_ThenCountsAllocatedTableCapacity(t *testing.T) {
	var a Archive
	empty := a.IndexMemoryBytes()
	a.index.parts = slices.Grow(a.index.parts, 256)
	a.index.groups = slices.Grow(a.index.groups, 64)
	a.index.named = map[string]partRange{"collection-samples": {}}
	got := a.IndexMemoryBytes()
	if got-empty < 256*16+64*16+int64(len("collection-samples")) {
		t.Fatalf("IndexMemoryBytes() = %d after reserving table space, empty = %d", got, empty)
	}
}
