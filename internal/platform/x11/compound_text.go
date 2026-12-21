//go:build linux

package x11

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// Compound text (COMPOUND_TEXT, the X Consortium's "Compound Text Encoding")
// is how XIM servers that speak through Xlib's converters, ibus-x11 among
// them, send preedit and committed text. It is ISO 2022 with GL starting as
// ASCII and GR as the right half of ISO 8859-1; escape sequences switch
// GL or GR to other 94, 96 or 94x94 character sets, and extended segments
// carry encodings ISO 2022 has no designation for, UTF-8 among them.

// ctSet is a character set designated to GL or GR.
type ctSet struct {
	width int // bytes per character: 1, or 2 for a 94x94 set
	// decode converts one character, its bytes with the high bit set as in
	// GR, to a rune; ok is false for a byte the set does not define.
	decode func(b []byte) (r rune, ok bool)
}

var (
	ctASCII  = ctSet{width: 1, decode: func(b []byte) (rune, bool) { return rune(b[0] & 0x7f), true }}
	ctLatin1 = ctSet{width: 1, decode: func(b []byte) (rune, bool) { return rune(b[0]), true }}
)

// ctJISRoman is JIS X 0201 Roman: ASCII but for the yen sign and overline.
var ctJISRoman = ctSet{width: 1, decode: func(b []byte) (rune, bool) {
	switch c := b[0] & 0x7f; c {
	case 0x5c:
		return '\u00a5', true
	case 0x7e:
		return '\u203e', true
	default:
		return rune(c), true
	}
}}

// ctJISKatakana is JIS X 0201 Katakana, the half-width forms.
var ctJISKatakana = ctSet{width: 1, decode: func(b []byte) (rune, bool) {
	c := b[0] | 0x80
	if c < 0xa1 || c > 0xdf {
		return 0, false
	}
	return rune(c-0xa1) + '\uff61', true
}}

// ctEncodingSet decodes the GR form of a character with an x/text
// encoding, after prefix (the EUC-JP single shift of JIS X 0212).
func ctEncodingSet(width int, enc encoding.Encoding, prefix ...byte) ctSet {
	return ctSet{width: width, decode: func(b []byte) (rune, bool) {
		src := make([]byte, 0, len(prefix)+len(b))
		src = append(src, prefix...)
		for _, c := range b {
			src = append(src, c|0x80)
		}
		out, err := enc.NewDecoder().Bytes(src)
		if err != nil {
			return 0, false
		}
		r, _ := utf8.DecodeRune(out)
		if r == utf8.RuneError || r == '\ufffd' {
			return 0, false
		}
		return r, true
	}}
}

// ctSet94 answers the 94-character set of an ESC ( F or ESC ) F designation.
func ctSet94(final byte) (ctSet, bool) {
	switch final {
	case 'B':
		return ctASCII, true
	case 'J':
		return ctJISRoman, true
	case 'I':
		return ctJISKatakana, true
	}
	return ctSet{}, false
}

// ctSet96 answers the 96-character set of an ESC - F designation, the right
// halves of the ISO 8859 parts.
func ctSet96(final byte) (ctSet, bool) {
	var cm *charmap.Charmap
	switch final {
	case 'A':
		return ctLatin1, true
	case 'B':
		cm = charmap.ISO8859_2
	case 'C':
		cm = charmap.ISO8859_3
	case 'D':
		cm = charmap.ISO8859_4
	case 'F':
		cm = charmap.ISO8859_7
	case 'G':
		cm = charmap.ISO8859_6
	case 'H':
		cm = charmap.ISO8859_8
	case 'L':
		cm = charmap.ISO8859_5
	case 'M':
		cm = charmap.ISO8859_9
	case 'T':
		cm = charmap.Windows874 // TIS-620, ISO 8859-11
	case 'V':
		cm = charmap.ISO8859_10
	case 'Y':
		cm = charmap.ISO8859_13
	case '_':
		cm = charmap.ISO8859_14
	case 'b':
		cm = charmap.ISO8859_15
	case 'f':
		cm = charmap.ISO8859_16
	default:
		return ctSet{}, false
	}
	return ctEncodingSet(1, cm), true
}

// ctSet9494 answers the 94x94 set of an ESC $ ( F or ESC $ ) F designation.
func ctSet9494(final byte) (ctSet, bool) {
	switch final {
	case 'A':
		return ctEncodingSet(2, simplifiedchinese.GBK), true // GB 2312 as EUC-CN
	case 'B', '@':
		return ctEncodingSet(2, japanese.EUCJP), true // JIS X 0208
	case 'C':
		return ctEncodingSet(2, korean.EUCKR), true // KS C 5601
	case 'D':
		return ctEncodingSet(2, japanese.EUCJP, 0x8f), true // JIS X 0212
	}
	return ctSet{}, false
}

// ctExtendedSegment decodes the bytes of an extended segment by the name of
// its encoding.
func ctExtendedSegment(name string, data []byte) string {
	var enc encoding.Encoding
	switch strings.ToUpper(name) {
	case "UTF-8", "ISO10646-1":
		return strings.ToValidUTF8(string(data), "\ufffd")
	case "KOI8-R":
		enc = charmap.KOI8R
	case "KOI8-U":
		enc = charmap.KOI8U
	case "BIG5-0", "BIG5":
		enc = traditionalchinese.Big5
	case "ISO8859-14":
		enc = charmap.ISO8859_14
	case "ISO8859-15":
		enc = charmap.ISO8859_15
	default:
		return "\ufffd"
	}
	out, err := enc.NewDecoder().Bytes(data)
	if err != nil {
		return "\ufffd"
	}
	return string(out)
}

// DecodeCompoundText converts compound text to UTF-8. Characters it cannot
// decode become U+FFFD; direction controls and unknown escapes are dropped.
func DecodeCompoundText(ct []byte) string {
	var b strings.Builder
	gl, gr := ctASCII, ctLatin1
	put := func(set ctSet, chars []byte) {
		if r, ok := set.decode(chars); ok {
			b.WriteRune(r)
		} else {
			b.WriteRune('\ufffd')
		}
	}
	for i := 0; i < len(ct); {
		c := ct[i]
		switch {
		case c == 0x1b:
			i = ctEscape(ct, i, &gl, &gr, &b)
		case c == 0x9b:
			// CSI: a direction control, up to its final byte.
			i++
			for i < len(ct) && (ct[i] < 0x40 || ct[i] > 0x7e) {
				i++
			}
			i++
		case c == '\t' || c == '\n':
			b.WriteByte(c)
			i++
		case c == 0x20:
			b.WriteByte(' ')
			i++
		case c > 0x20 && c < 0x7f:
			if i+gl.width > len(ct) {
				return b.String()
			}
			put(gl, ct[i:i+gl.width])
			i += gl.width
		case c >= 0xa0:
			if i+gr.width > len(ct) {
				return b.String()
			}
			put(gr, ct[i:i+gr.width])
			i += gr.width
		default:
			i++ // other C0 and C1 controls
		}
	}
	return b.String()
}

// ctEscape applies the escape sequence at ct[i] and returns the index after
// it, or after the segment it opens.
func ctEscape(ct []byte, i int, gl, gr *ctSet, b *strings.Builder) int {
	rest := ct[i+1:]
	switch {
	case len(rest) >= 2 && rest[0] == '(':
		if s, ok := ctSet94(rest[1]); ok {
			*gl = s
		}
		return i + 3
	case len(rest) >= 2 && rest[0] == ')':
		if s, ok := ctSet94(rest[1]); ok {
			*gr = s
		}
		return i + 3
	case len(rest) >= 2 && rest[0] == '-':
		if s, ok := ctSet96(rest[1]); ok {
			*gr = s
		}
		return i + 3
	case len(rest) >= 3 && rest[0] == '$' && (rest[1] == '(' || rest[1] == ')'):
		if s, ok := ctSet9494(rest[2]); ok {
			if rest[1] == '(' {
				*gl = s
			} else {
				*gr = s
			}
		}
		return i + 4
	case len(rest) >= 2 && rest[0] == '$' && rest[1] >= '@' && rest[1] <= 'B':
		// ESC $ F, the short ISO 2022 form for GL.
		if s, ok := ctSet9494(rest[1]); ok {
			*gl = s
		}
		return i + 3
	case len(rest) >= 2 && rest[0] == '%' && rest[1] == 'G':
		// UTF-8 up to ESC % @.
		start := i + 3
		end := strings.Index(string(ct[start:]), "\x1b%@")
		if end < 0 {
			b.WriteString(strings.ToValidUTF8(string(ct[start:]), "\ufffd"))
			return len(ct)
		}
		b.WriteString(strings.ToValidUTF8(string(ct[start:start+end]), "\ufffd"))
		return start + end + 3
	case len(rest) >= 5 && rest[0] == '%' && rest[1] == '/':
		// Extended segment: ESC % / F M L, then M L bytes holding the
		// encoding name, STX and the text.
		n := int(rest[3]&0x7f)*128 + int(rest[4]&0x7f)
		start := i + 6
		end := min(len(ct), start+n)
		seg := ct[start:end]
		if stx := strings.IndexByte(string(seg), 0x02); stx >= 0 {
			b.WriteString(ctExtendedSegment(string(seg[:stx]), seg[stx+1:]))
		}
		return end
	}
	// Unknown: skip intermediate bytes and the final byte.
	j := i + 1
	for j < len(ct) && ct[j] >= 0x20 && ct[j] <= 0x2f {
		j++
	}
	return j + 1
}
