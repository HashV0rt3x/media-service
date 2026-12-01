// Package subtitle turns uploaded subtitle files (SRT, WebVTT) in common encodings into
// sanitised cues and segmented WebVTT for HLS.
package subtitle

import (
	"bytes"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Encodings reported by Decode.
const (
	EncUTF8        = "utf-8"
	EncUTF8BOM     = "utf-8-bom"
	EncUTF16LE     = "utf-16le"
	EncUTF16BE     = "utf-16be"
	EncWindows1251 = "windows-1251"
)

// Decode detects the text encoding of b and returns UTF-8 text with "\n" line endings.
// Order: byte order marks (UTF-8, UTF-16 LE/BE), BOM-less UTF-16 (zero bytes in alternate
// positions), valid UTF-8, and Windows-1251 otherwise (the usual encoding of Russian and
// Uzbek Cyrillic files from Windows tools).
func Decode(b []byte) (string, string) {
	var s, enc string
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		s, enc = strings.ToValidUTF8(string(b[3:]), "�"), EncUTF8BOM
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}):
		s, enc = decodeUTF16(b[2:], false), EncUTF16LE
	case bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		s, enc = decodeUTF16(b[2:], true), EncUTF16BE
	case looksUTF16(b, false):
		s, enc = decodeUTF16(b, false), EncUTF16LE
	case looksUTF16(b, true):
		s, enc = decodeUTF16(b, true), EncUTF16BE
	case utf8.Valid(b):
		s, enc = string(b), EncUTF8
	default:
		s, enc = decode1251(b), EncWindows1251
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s, enc
}

// looksUTF16 reports whether at least 40% of the code units of b have a zero high (BE: first)
// byte where ASCII text would — typical for BOM-less UTF-16 of SRT files (digits, colons).
func looksUTF16(b []byte, bigEndian bool) bool {
	n := len(b) / 2
	if n < 8 || len(b)%2 != 0 {
		return false
	}
	zeros := 0
	for i := 0; i < n; i++ {
		hi := b[2*i+1]
		if bigEndian {
			hi = b[2*i]
		}
		if hi == 0 {
			zeros++
		}
	}
	return zeros*10 >= n*4
}

func decodeUTF16(b []byte, bigEndian bool) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if bigEndian {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	return string(utf16.Decode(u))
}

// cp1251 maps bytes 0x80–0xBF of Windows-1251; 0xC0–0xFF are А–я (U+0410–U+044F).
var cp1251 = [64]rune{
	0x0402, 0x0403, 0x201A, 0x0453, 0x201E, 0x2026, 0x2020, 0x2021, 0x20AC, 0x2030, 0x0409, 0x2039, 0x040A, 0x040C, 0x040B, 0x040F,
	0x0452, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0xFFFD, 0x2122, 0x0459, 0x203A, 0x045A, 0x045C, 0x045B, 0x045F,
	0x00A0, 0x040E, 0x045E, 0x0408, 0x00A4, 0x0490, 0x00A6, 0x00A7, 0x0401, 0x00A9, 0x0404, 0x00AB, 0x00AC, 0x00AD, 0x00AE, 0x0407,
	0x00B0, 0x00B1, 0x0406, 0x0456, 0x0491, 0x00B5, 0x00B6, 0x00B7, 0x0451, 0x2116, 0x0454, 0x00BB, 0x0458, 0x0405, 0x0455, 0x0457,
}

func decode1251(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b) * 2)
	for _, c := range b {
		switch {
		case c < 0x80:
			sb.WriteByte(c)
		case c < 0xC0:
			sb.WriteRune(cp1251[c-0x80])
		default:
			sb.WriteRune(rune(0x0410 + int(c-0xC0)))
		}
	}
	return sb.String()
}
