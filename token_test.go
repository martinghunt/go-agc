package agc

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestTokenReader_GivenEncodedDelta_WhenIterated_ThenReportsStoredCoordinates(t *testing.T) {
	ref := []byte{0, 1, 2, 3, 0, 1}
	r := NewTokenReader(ref, []byte("!D0,0.\x1e0\x04"), 2)
	want := []Token{{Kind: Literal, RefPos: 0, Len: 1, Code: 0, SameAsRef: true}, {Kind: Literal, RefPos: 1, Len: 1, Code: 3}, {Kind: Match, RefPos: 2, Len: 2}, {Kind: NRun, RefPos: 4, Len: 4}}
	var got []Token
	for token, ok := r.Next(); ok; token, ok = r.Next() {
		got = append(got, token)
	}
	if err := r.Err(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens=%+v err=%v", got, err)
	}
	if _, ok := r.Next(); ok {
		t.Fatal("reader resumed after EOF")
	}
}
func TestTokenReader_GivenEveryLiteral_WhenRead_ThenAcceptsAThroughUWithoutImplyingSubstitution(t *testing.T) {
	ref := make([]byte, 21)
	for i := range ref {
		ref[i] = byte(i)
	}
	r := NewTokenReader(ref, []byte("ABCDEFGHIJKLMNOPQRSTU"), 2)
	for i := 0; i < 21; i++ {
		tok, ok := r.Next()
		if !ok || tok.Kind != Literal || tok.RefPos != int64(i) || tok.Len != 1 || tok.Code != byte(i) || tok.SameAsRef {
			t.Fatalf("literal %d: %+v %v", i, tok, ok)
		}
	}
	if _, ok := r.Next(); ok || r.Err() != nil {
		t.Fatalf("end: %v", r.Err())
	}
}
func TestTokenReader_GivenMatchAndRuns_WhenRead_ThenUsesPredictedReferencePositions(t *testing.T) {
	ref := []byte{0, 1, 2, 3, 0, 1, 2, 3, 0, 1}
	for _, tt := range []struct {
		delta string
		want  []Token
	}{
		{"2,1.", []Token{{Kind: Match, RefPos: 2, Len: 3}}}, {"4.", []Token{{Kind: Match, RefPos: 4, Len: 6}}},
		{"0,0.-2,0.", []Token{{Kind: Match, RefPos: 0, Len: 2}, {Kind: Match, RefPos: 0, Len: 2}}},
		{"A\x1e3\x04!", []Token{{Kind: Literal, RefPos: 0, Len: 1, Code: 0}, {Kind: NRun, RefPos: 1, Len: 7}, {Kind: Literal, RefPos: 1, Len: 1, Code: 1, SameAsRef: true}}},
		{"AAAAAAAAAAAA\x1e0\x04", append([]Token(nil), func() []Token {
			v := make([]Token, 12)
			for i := range v {
				v[i] = Token{Kind: Literal, RefPos: int64(i), Len: 1}
			}
			return append(v, Token{Kind: NRun, RefPos: 12, Len: 4})
		}()...)},
	} {
		t.Run(fmt.Sprintf("%q", tt.delta), func(t *testing.T) {
			r := NewTokenReader(ref, []byte(tt.delta), 2)
			var got []Token
			for tok, ok := r.Next(); ok; tok, ok = r.Next() {
				got = append(got, tok)
			}
			if r.Err() != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v %v", got, r.Err())
			}
		})
	}
}
func TestTokenReader_GivenMalformedInput_WhenIterated_ThenReportsCorruptionAndStops(t *testing.T) {
	for _, s := range []string{"5,0.", "0,9.", "0,0", "x", "V", "\x1e3", "\x1e\x04", "-1,0.", "!!!!!", "99999999999999999999,0.", "A9223372036854775807,0.", "0,9223372036854775807.", "\x1e9223372036854775807\x04"} {
		r := NewTokenReader([]byte{0, 1, 2, 3}, []byte(s), 1)
		for _, ok := r.Next(); ok; _, ok = r.Next() {
		}
		err := r.Err()
		if !errors.Is(err, ErrCorruptArchive) {
			t.Errorf("%q: %v", s, err)
		}
		if _, ok := r.Next(); ok || r.Err() != err {
			t.Errorf("%q resumed", s)
		}
	}
	r := NewTokenReader(nil, nil, 2)
	if _, ok := r.Next(); ok || r.Err() != nil {
		t.Fatalf("empty input: %v", r.Err())
	}
}
func reconstructTokens(ref, delta []byte, minMatch uint32, limit int) ([]byte, error) {
	r := NewTokenReader(ref, delta, minMatch)
	out := make([]byte, 0)
	for tok, ok := r.Next(); ok; tok, ok = r.Next() {
		if tok.Len > int64(limit-len(out)) {
			return nil, fmt.Errorf("length limit")
		}
		switch tok.Kind {
		case Literal:
			out = append(out, tok.Code)
		case Match:
			out = append(out, ref[tok.RefPos:tok.RefPos+tok.Len]...)
		case NRun:
			out = append(out, bytes.Repeat([]byte{4}, int(tok.Len))...)
		}
	}
	return out, r.Err()
}
func TestTokenReader_GivenGeneratedFixture_WhenReconstructed_ThenMatchesExistingDecoder(t *testing.T) {
	data, err := osReadReferenceFixture()
	if err != nil {
		t.Fatal(err)
	}
	a, err := OpenReaderAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	p, err := a.Params()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	err = a.WalkCollection(func(c CollectionContig) error {
		for _, s := range c.Segments {
			if s.Group < RawGroups || s.InGroup == 0 {
				continue
			}
			ref, err := a.Reference(s.Group)
			if err != nil {
				return err
			}
			id := s.InGroup - 1
			pack, err := a.Pack(s.Group, int(id/p.PackCardinality))
			if err != nil {
				return err
			}
			delta := pack[id%p.PackCardinality]
			got, err := reconstructTokens(ref, delta, p.MinMatchLen, int(s.Length))
			if err != nil {
				return err
			}
			want, err := decodeLZ(ref, delta, p.MinMatchLen, s.Length)
			if err != nil {
				return err
			}
			if !bytes.Equal(got, want) || len(got) != int(s.Length) {
				return fmt.Errorf("group %d member %d differs", s.Group, s.InGroup)
			}
			count++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no delta members")
	}
}
func TestTokenReader_GivenOverflowingInternalCoordinates_WhenRead_ThenReturnsCorruptArchive(t *testing.T) {
	r := NewTokenReader([]byte{0}, []byte("A"), 1)
	r.predicted = math.MaxInt64
	if _, ok := r.Next(); ok || !errors.Is(r.Err(), ErrCorruptArchive) {
		t.Fatalf("overflow: %v", r.Err())
	}
}

func osReadReferenceFixture() ([]byte, error) {
	encoded, err := os.ReadFile("testdata/segment_reference.agc.b64")
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
}

func FuzzTokenReader(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 0, 1}, []byte("!D0,0.\x1e0\x04"), uint8(2))
	f.Add([]byte{0, 1, 2, 3}, []byte("0."), uint8(1))
	f.Fuzz(func(t *testing.T, ref, delta []byte, match uint8) {
		if len(ref) > 4096 || len(delta) > 4096 {
			return
		}
		got, err := reconstructTokens(ref, delta, uint32(match), 8192)
		if err != nil {
			return
		}
		want, err := decodeLZ(ref, delta, uint32(match), uint32(len(got)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("token reconstruction %x existing %x error %v", got, want, err)
		}
	})
}

func BenchmarkTokenReader(b *testing.B) {
	ref := bytes.Repeat([]byte{0, 1, 2, 3}, 500)
	delta := []byte("!D0,4.A\x1e3\x04-4,2.0.")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := NewTokenReader(ref, delta, 2)
		for _, ok := r.Next(); ok; _, ok = r.Next() {
		}
		if err := r.Err(); err != nil {
			b.Fatal(err)
		}
	}
}
