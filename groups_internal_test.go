package agc

import (
	"os"
	"testing"
)

func FuzzCanonicalGroupStream(f *testing.F) {
	for _, s := range []string{"x0d", "xGr", "x01r", "x#####3d", "xG0r", "x#####4d", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		id, ok := parseCanonicalGroupStream(s)
		if ok {
			if s != segmentStreamName(id, s[len(s)-1]) {
				t.Fatalf("accepted noncanonical %q for %d", s, id)
			}
		}
	})
}
func BenchmarkGroupsRealArchiveCold(b *testing.B) {
	path := os.Getenv("GO_AGC_BENCH_ARCHIVE")
	if path == "" {
		b.Skip("set GO_AGC_BENCH_ARCHIVE to an AGC v3 archive")
	}
	a, err := Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer a.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.groups = nil
		a.groupsLoaded = false
		if _, err := a.Groups(); err != nil {
			b.Fatal(err)
		}
	}
}
