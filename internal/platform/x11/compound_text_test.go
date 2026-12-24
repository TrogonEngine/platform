//go:build linux

package x11

import "testing"

func TestDecodeCompoundText(t *testing.T) {
	for _, c := range []struct {
		name string
		ct   string
		want string
	}{
		{"ascii", "hello, world", "hello, world"},
		{"latin-1 right half", "caf\xe9 na\xefve", "café naïve"},
		{"tab and newline", "a\tb\nc", "a\tb\nc"},
		// GB 2312 0x4463 is 你 (EUC-CN C4 E3), 0x3A43 is 好.
		{"gb2312 in GL", "\x1b$(ADc:C\x1b(B!", "你好!"},
		// JIS X 0208 0x467C 0x4B5C is 日本.
		{"jis x0208 in GL", "\x1b$(BF|K\\\x1b(Bgo", "日本go"},
		// KS C 5601 in GR: EUC-KR C7 D1 B1 DB is 한글.
		{"ksc5601 in GR", "\x1b$)C\xc7\xd1\xb1\xdb", "한글"},
		{"jis x0201 katakana in GR", "\x1b)I\xb1\xb2", "ｱｲ"},
		// ISO 8859-7 right half: E1 E2 is αβ.
		{"greek", "\x1b-F\xe1\xe2", "αβ"},
		{"cyrillic", "\x1b-L\xd0\xd1", "аб"},
		{"utf-8 segment", "x\x1b%G\xf0\x9f\x98\x80\xc3\xa9\x1b%@y", "x😀éy"},
		{"utf-8 segment to the end", "\x1b%G\xe2\x82\xac", "€"},
		// Extended segment: ESC % / 1, length M L, name, STX, text.
		{"koi8-r extended segment", "\x1b%/1\x80\x89KOI8-R\x02\xc1\xc2", "аб"},
		{"direction controls dropped", "\x9b1]ab\x9b]", "ab"},
		{"unknown escape skipped", "a\x1b(Zb", "ab"},
		{"undefined jis x0201 byte", "\x1b)I\xe0", "\ufffd"},
	} {
		if got := DecodeCompoundText([]byte(c.ct)); got != c.want {
			t.Errorf("%s: DecodeCompoundText(%q) = %q, want %q", c.name, c.ct, got, c.want)
		}
	}
}

func FuzzDecodeCompoundText(f *testing.F) {
	f.Add([]byte("\x1b$(ADc\x1b%G\xe2\x82\xac\x1b%@\x1b%/1\x80\x89KOI8-R\x02\xc1"))
	f.Fuzz(func(t *testing.T, ct []byte) {
		_ = DecodeCompoundText(ct)
	})
}
