package agc_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/martinghunt/go-agc"
)

func referenceFixture(tb testing.TB) []byte {
	tb.Helper()
	encoded, err := os.ReadFile(filepath.Join("testdata", "segment_reference.agc.b64"))
	if err != nil {
		tb.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil {
		tb.Fatal(err)
	}
	return data
}
func referenceFixtureArchive(tb testing.TB) *agc.Archive {
	tb.Helper()
	data := referenceFixture(tb)
	a, err := agc.OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = a.Close() })
	return a
}
func TestReference_GivenReferenceContig_WhenAssembledFromReferences_ThenMatchesCLI(t *testing.T) {
	exe := referenceAGC(t)
	data := referenceFixture(t)
	path := filepath.Join(t.TempDir(), "synthetic.agc")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	a := referenceFixtureArchive(t)
	p, err := a.Params()
	if err != nil {
		t.Fatal(err)
	}
	var assembled []byte
	found := false
	reversed := false
	err = a.WalkCollection(func(c agc.CollectionContig) error {
		if c.Sample.Name != "ref" || c.Name != "chr1" {
			return nil
		}
		found = true
		for i, s := range c.Segments {
			if s.Group < agc.RawGroups || s.InGroup != 0 {
				return fmt.Errorf("expected reference member: %+v", s)
			}
			codes, err := a.Reference(s.Group)
			if err != nil {
				return err
			}
			if len(codes) != int(s.Length) {
				return fmt.Errorf("wrong length")
			}
			if s.Reversed {
				reversed = true
				for l, r := 0, len(codes)-1; l <= r; l, r = l+1, r-1 {
					a, b := codes[l], codes[r]
					if a < 4 {
						a = 3 - a
					}
					if b < 4 {
						b = 3 - b
					}
					codes[l], codes[r] = b, a
				}
			}
			if i > 0 {
				codes = codes[p.K:]
			}
			for _, v := range codes {
				if int(v) >= len("ACGTNRYSWKMBDHVU") {
					return fmt.Errorf("invalid code %d", v)
				}
				assembled = append(assembled, "ACGTNRYSWKMBDHVU"[v])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !found || !reversed {
		t.Fatal("fixture did not exercise reference and reversed segments")
	}
	out, err := exec.Command(exe, "getctg", "-l", "0", path, "chr1@ref").Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	if len(lines) < 2 || string(lines[0]) != ">chr1" || !bytes.Equal(bytes.Join(lines[1:], nil), assembled) {
		t.Fatal("reference segments do not reconstruct CLI contig")
	}
}

func referenceGroups(tb testing.TB, a *agc.Archive) []uint32 {
	tb.Helper()
	var groups []uint32
	seen := map[uint32]bool{}
	err := a.WalkCollection(func(c agc.CollectionContig) error {
		for _, s := range c.Segments {
			if s.Group >= agc.RawGroups && !seen[s.Group] {
				groups = append(groups, s.Group)
				seen[s.Group] = true
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	if len(groups) == 0 {
		tb.Fatal("no groups")
	}
	return groups
}
func BenchmarkReferenceRepeated(b *testing.B) {
	a := referenceFixtureArchive(b)
	group := referenceGroups(b, a)[0]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := a.Reference(group); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkReferenceIndexBuilder(b *testing.B) {
	a := referenceFixtureArchive(b)
	groups := referenceGroups(b, a)
	accesses := append(append([]uint32(nil), groups...), groups...)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cache := make(map[uint32][]byte, len(groups))
		for _, g := range accesses {
			if _, ok := cache[g]; ok {
				continue
			}
			ref, err := a.Reference(g)
			if err != nil {
				b.Fatal(err)
			}
			cache[g] = ref
		}
	}
}
