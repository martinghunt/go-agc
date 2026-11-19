package agc_test

import (
	"fmt"
	"testing"

	"github.com/martinghunt/go-agc"
)

func ExampleNewTokenReader() {
	// The reference ACGTAC uses numeric nucleotide codes.
	reference := []byte{0, 1, 2, 3, 0, 1}
	r := agc.NewTokenReader(reference, []byte("!D0,0.\x1e0\x04"), 2)
	for token, ok := r.Next(); ok; token, ok = r.Next() {
		fmt.Printf("kind=%d ref=%d length=%d code=%d same=%t\n", token.Kind, token.RefPos, token.Len, token.Code, token.SameAsRef)
	}
	if err := r.Err(); err != nil {
		panic(err)
	}
	// Output:
	// kind=0 ref=0 length=1 code=0 same=true
	// kind=0 ref=1 length=1 code=3 same=false
	// kind=1 ref=2 length=2 code=0 same=false
	// kind=2 ref=4 length=4 code=0 same=false
}

func TestTokenReader_GivenCallerOwnedInputs_WhenArchiveClosed_ThenRemainsUsable(t *testing.T) {
	a := referenceFixtureArchive(t)
	ref, err := a.Reference(17)
	if err != nil {
		t.Fatal(err)
	}
	pack, err := a.Pack(17, 0)
	if err != nil {
		t.Fatal(err)
	}
	params, err := a.Params()
	if err != nil {
		t.Fatal(err)
	}
	if len(pack) == 0 {
		t.Fatal("no delta")
	}
	reader := agc.NewTokenReader(ref, pack[0], params.MinMatchLen)
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ok := reader.Next(); ok; _, ok = reader.Next() {
		count++
	}
	if err := reader.Err(); err != nil || count == 0 {
		t.Fatalf("tokens %d: %v", count, err)
	}
}
