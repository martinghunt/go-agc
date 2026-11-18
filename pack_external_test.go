package agc_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/martinghunt/go-agc"
)

func TestPack_GivenGeneratedV3Collection_WhenAccessingEachReferencedMember_ThenFindsPackAndSlot(t *testing.T) {
	a := referenceFixtureArchive(t)
	p, err := a.Params()
	if err != nil {
		t.Fatal(err)
	}
	type key struct {
		g    uint32
		pack int
	}
	cache := map[key][][]byte{}
	raw, delta, partial := false, false, false
	err = a.WalkCollection(func(c agc.CollectionContig) error {
		for _, s := range c.Segments {
			m := s.InGroup
			if s.Group >= agc.RawGroups {
				if m == 0 {
					continue
				}
				m--
				delta = true
			} else {
				raw = true
			}
			k := key{s.Group, int(m / p.PackCardinality)}
			pack, ok := cache[k]
			if !ok {
				var err error
				pack, err = a.Pack(k.g, k.pack)
				if err != nil {
					return err
				}
				cache[k] = pack
				if len(pack) < int(p.PackCardinality) {
					partial = true
				}
			}
			slot := int(m % p.PackCardinality)
			if slot >= len(pack) {
				return fmt.Errorf("group %d member %d slot %d missing", s.Group, s.InGroup, slot)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !delta || !partial {
		t.Fatalf("coverage: raw=%v delta=%v partial=%v", raw, delta, partial)
	}
}
func TestPack_GivenToyRawSegment_WhenConvertedToContig_ThenMatchesCLI(t *testing.T) {
	exe := referenceAGC(t)
	data := toyArchive(t)
	path := filepath.Join(t.TempDir(), "toy.agc")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	members, err := a.Pack(1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(members) <= 1 {
		t.Fatal("missing member")
	}
	seq := make([]byte, len(members[1]))
	for i, c := range members[1] {
		if int(c) >= len("ACGTNRYSWKMBDHVU") {
			t.Fatal("invalid code")
		}
		seq[i] = "ACGTNRYSWKMBDHVU"[c]
	}
	out, err := exec.Command(exe, "getctg", "-l", "0", path, "chr1@ref").Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	if len(lines) < 2 || !bytes.Equal(bytes.Join(lines[1:], nil), seq) {
		t.Fatal("pack differs from AGC CLI contig")
	}
}
func BenchmarkPackGeneratedFixture(b *testing.B) {
	a := referenceFixtureArchive(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.Pack(17, 0); err != nil {
			b.Fatal(err)
		}
	}
}
