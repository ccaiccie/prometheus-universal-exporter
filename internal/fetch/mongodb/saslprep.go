package mongodb

import (
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/bidi"
	"golang.org/x/text/unicode/norm"
)

// saslPrep prepares a SCRAM-SHA-256 password as RFC 4013's SASLprep does,
// as MongoDB's drivers do before they hash it and the server did when the
// user was made (RFC 7677): the characters commonly mapped to nothing
// (RFC 3454 table B.1) dropped, the spaces other than ASCII's (C.1.2)
// made ASCII's, the result normalized to NFKC, and refused when it holds a
// prohibited character (C.1.2 to C.9) or mixes right-to-left and
// left-to-right text against RFC 3454's § 6. A password of ASCII letters,
// digits and punctuation comes out as it went in. Code points that Unicode
// 3.2 left unassigned are taken, as a query's are, and the tables of
// normalization and bidirectional classes are today's Unicode's.
func saslPrep(password string) (string, error) {
	if !utf8.ValidString(password) {
		return "", errors.New("the password is not UTF-8")
	}
	var mapped strings.Builder
	for _, r := range password {
		switch {
		case mappedToNothing(r):
		case nonASCIISpace(r):
			mapped.WriteByte(' ')
		default:
			mapped.WriteRune(r)
		}
	}
	prepared := norm.NFKC.String(mapped.String())
	var rtl, ltr bool
	for _, r := range prepared {
		if prohibited(r) {
			return "", errors.New("the password holds a character SASLprep prohibits, such as a control character or one of private use")
		}
		switch p, _ := bidi.LookupRune(r); p.Class() {
		case bidi.R, bidi.AL:
			rtl = true
		case bidi.L:
			ltr = true
		}
	}
	if rtl {
		first, _ := utf8.DecodeRuneInString(prepared)
		last, _ := utf8.DecodeLastRuneInString(prepared)
		if ltr || !rightToLeft(first) || !rightToLeft(last) {
			return "", errors.New("the password mixes right-to-left text with left-to-right text, or does not begin and end with right-to-left, which SASLprep refuses")
		}
	}
	return prepared, nil
}

// rightToLeft is RFC 3454's table D.1, by today's classes.
func rightToLeft(r rune) bool {
	p, _ := bidi.LookupRune(r)
	return p.Class() == bidi.R || p.Class() == bidi.AL
}

// mappedToNothing is RFC 3454's table B.1.
func mappedToNothing(r rune) bool {
	switch {
	case r == 0x00ad, r == 0x034f, r == 0x1806, r >= 0x180b && r <= 0x180d,
		r >= 0x200b && r <= 0x200d, r == 0x2060, r >= 0xfe00 && r <= 0xfe0f, r == 0xfeff:
		return true
	}
	return false
}

// nonASCIISpace is RFC 3454's table C.1.2.
func nonASCIISpace(r rune) bool {
	switch {
	case r == 0x00a0, r == 0x1680, r >= 0x2000 && r <= 0x200b, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

// prohibited is RFC 4013's prohibited output, RFC 3454's tables C.1.2 and
// C.2.1 to C.9; surrogates (C.5) are no runes of valid UTF-8.
func prohibited(r rune) bool {
	switch {
	case nonASCIISpace(r),
		r < 0x20 || r == 0x7f,                                         // C.2.1
		r >= 0x80 && r <= 0x9f, r == 0x06dd, r == 0x070f, r == 0x180e, // C.2.2
		r == 0x200c, r == 0x200d, r == 0x2028, r == 0x2029,
		r >= 0x2060 && r <= 0x2063, r >= 0x206a && r <= 0x206f, r == 0xfeff,
		r >= 0xfff9 && r <= 0xfffc, r >= 0x1d173 && r <= 0x1d17a,
		r >= 0xe000 && r <= 0xf8ff, r >= 0xf0000 && r <= 0xffffd, r >= 0x100000 && r <= 0x10fffd, // C.3
		r >= 0xfdd0 && r <= 0xfdef, r&0xfffe == 0xfffe, // C.4
		r >= 0xfff9 && r <= 0xfffd,                                                     // C.6
		r >= 0x2ff0 && r <= 0x2ffb,                                                     // C.7
		r == 0x0340, r == 0x0341, r == 0x200e, r == 0x200f, r >= 0x202a && r <= 0x202e, // C.8
		r == 0xe0001, r >= 0xe0020 && r <= 0xe007f: // C.9
		return true
	}
	return false
}
