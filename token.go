package agc

// LZ-diff token decoding is derived from REFRESH Bioinformatics Group's AGC
// lz_diff.cpp, distributed under the MIT license. See THIRD_PARTY_NOTICES.md
// and third_party/agc.LICENSE.

import (
	"fmt"
	"math"
)

// TokenKind identifies the kind of an LZ-diff token.
type TokenKind uint8

const (
	// Literal emits one nucleotide code.
	Literal TokenKind = iota
	// Match copies bases from the group reference.
	Match
	// NRun emits a run of N bases.
	NRun
)

// Token describes an LZ-diff operation in the stored orientation.
type Token struct {
	Kind TokenKind
	// RefPos is a zero-based reference coordinate. For Match it is the actual
	// copy start. For Literal and NRun it is a prediction, not necessarily an
	// aligned reference base, and can lie beyond the reference end.
	RefPos int64
	// Len is the number of member bases emitted by this token.
	Len int64
	// Code is the value emitted by a Literal. Encoded 'A' through 'U' map to
	// 0 through 20; values above 15 are not in the supported IUPAC alphabet.
	Code byte
	// SameAsRef marks a Literal encoded as '!'; Code is taken from the reference.
	// A regular literal can equal the reference without this flag being set.
	SameAsRef bool
}

// TokenReader iterates a reference-based member's encoded LZ-diff. A reader
// is not safe for concurrent use; independent readers can share immutable input.
type TokenReader struct {
	reference []byte
	encoded   []byte
	minMatch  int64
	pos       int
	predicted int64
	err       error
}

// NewTokenReader returns an iterator using the group reference and the archive's
// MinMatchLen. It borrows both slices: the caller must not modify them until
// iteration ends. The reader can outlive the archive that supplied the slices.
// Token lengths do not validate a descriptor's total segment length; callers
// needing that guarantee must sum lengths with overflow checks and compare the
// result against the descriptor.
func NewTokenReader(reference, encoded []byte, minMatchLen uint32) *TokenReader {
	return &TokenReader{reference: reference, encoded: encoded, minMatch: int64(minMatchLen)}
}

// Err returns the decoding error, if any, after Next returns false.
func (r *TokenReader) Err() error { return r.err }

// Next returns the next token, or false at end of input or on corruption.
// Errors wrap ErrCorruptArchive and remain available through Err.
func (r *TokenReader) Next() (Token, bool) {
	if r.err != nil || r.pos >= len(r.encoded) {
		return Token{}, false
	}
	b := r.encoded[r.pos]
	switch {
	case (b >= 'A' && b <= 'U') || b == '!':
		if r.predicted == math.MaxInt64 {
			return r.fail("literal position overflow")
		}
		r.pos++
		tok := Token{Kind: Literal, RefPos: r.predicted, Len: 1}
		if b == '!' {
			if r.predicted < 0 || r.predicted >= int64(len(r.reference)) {
				return r.fail("literal reference position out of bounds")
			}
			tok.Code = r.reference[r.predicted]
			tok.SameAsRef = true
		} else {
			tok.Code = b - 'A'
		}
		r.predicted++
		return tok, true
	case b == 30:
		length, next, err := readDecimal(r.encoded, r.pos+1)
		if err != nil || length < 0 || length > maxSequenceBlockSize || next >= len(r.encoded) || r.encoded[next] != 4 {
			return r.fail("invalid N run")
		}
		r.pos = next + 1
		return Token{Kind: NRun, RefPos: r.predicted, Len: length + 4}, true
	default:
		delta, next, err := readDecimal(r.encoded, r.pos)
		if err != nil {
			return r.fail("invalid match position")
		}
		if (delta > 0 && r.predicted > math.MaxInt64-delta) || (delta < 0 && r.predicted < math.MinInt64-delta) {
			return r.fail("match position overflow")
		}
		refPos := r.predicted + delta
		r.pos = next
		if refPos < 0 || refPos > int64(len(r.reference)) {
			return r.fail("match exceeds reference")
		}
		var length int64
		if r.pos < len(r.encoded) && r.encoded[r.pos] == ',' {
			lengthDelta, after, err := readDecimal(r.encoded, r.pos+1)
			if err != nil || lengthDelta < 0 || lengthDelta > maxSequenceBlockSize || lengthDelta > math.MaxInt64-r.minMatch {
				return r.fail("invalid match length")
			}
			length = lengthDelta + r.minMatch
			r.pos = after
		} else {
			length = int64(len(r.reference)) - refPos
		}
		if r.pos >= len(r.encoded) || r.encoded[r.pos] != '.' {
			return r.fail("unterminated match")
		}
		r.pos++
		if length < 0 || length > int64(len(r.reference))-refPos {
			return r.fail("match exceeds reference")
		}
		r.predicted = refPos + length
		return Token{Kind: Match, RefPos: refPos, Len: length}, true
	}
}
func (r *TokenReader) fail(message string) (Token, bool) {
	r.err = fmt.Errorf("%w: %s at delta byte %d", ErrCorruptArchive, message, r.pos)
	return Token{}, false
}
