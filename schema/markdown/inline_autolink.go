package markdown

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// extendedAutolinkLength returns the length of the www link or URL rest that cmark-gfm's autolink extension
// reads at s[i], or 0. The extension takes the link's bytes as they are, brackets and backticks among them.
func extendedAutolinkLength(s string, i int) int {
	switch s[i] {
	case 'w':
		return wwwAutolinkLength(s, i)
	case ':':
		return urlAutolinkLength(s, i)
	}
	return 0
}

// wwwAutolinkLength is the extension's www_match: "www." after the text's start, white space or one of
// "*_~(", a domain with a dot, and the bytes [linkRunEnd] and [autolinkDelim] leave.
func wwwAutolinkLength(s string, i int) int {
	if i > 0 && !strings.ContainsRune("*_~(", rune(s[i-1])) && !isCmarkSpace(s[i-1]) {
		return 0
	}
	data := s[i:]
	if !strings.HasPrefix(data, "www.") {
		return 0
	}
	end := checkDomain(data, false)
	if end == 0 {
		return 0
	}
	return autolinkDelim(data, linkRunEnd(data, end))
}

// urlAutolinkLength is the extension's url_match at the ":" of s[i]: the ASCII letters before it spell a
// scheme isSafeAutolink takes, and the length counts from the ":".
func urlAutolinkLength(s string, i int) int {
	data := s[i:]
	if len(data) < 4 || data[1] != '/' || data[2] != '/' {
		return 0
	}
	from := i
	for from > 0 && isASCIILetter(s[from-1]) {
		from--
	}
	if !isSafeAutolink(s[from:]) {
		return 0
	}
	domain := checkDomain(data[3:], true)
	if domain == 0 {
		return 0
	}
	return autolinkDelim(data, linkRunEnd(data, 3+domain))
}

// isSafeAutolink is the extension's sd_autolink_issafe: link starts with one of its three schemes, in any
// case, and a host character follows it.
func isSafeAutolink(link string) bool {
	for _, scheme := range [...]string{"http://", "https://", "ftp://"} {
		if len(link) > len(scheme) && strings.EqualFold(link[:len(scheme)], scheme) && isHostChar(link[len(scheme):]) {
			return true
		}
	}
	return false
}

// checkDomain is the extension's check_domain: it returns where its read of host characters, hyphens, dots
// and underscores from data[1] stopped. It returns 0 for an underscore in the last two of at most eleven
// parts or, unless allowShort, for no dot.
func checkDomain(data string, allowShort bool) int {
	i, dots, under1, under2 := 1, 0, 0, 0
scan:
	for ; i < len(data)-1; i++ {
		if data[i] == '\\' && i < len(data)-2 {
			i++
		}
		switch {
		case data[i] == '_':
			under2++
		case data[i] == '.':
			under1, under2 = under2, 0
			dots++
		case data[i] != '-' && !isHostChar(data[i:]):
			break scan
		}
	}
	if (under1 > 0 || under2 > 0) && dots <= 10 {
		return 0
	}
	if !allowShort && dots == 0 {
		return 0
	}
	return i
}

func linkRunEnd(data string, end int) int {
	for end < len(data) && !isCmarkSpace(data[end]) && data[end] != '<' {
		end++
	}
	return end
}

// autolinkDelim is the extension's autolink_delim over data[:end], which holds no "<". It drops from the
// link's end, repeatedly, an unbalanced ")", one of ?!.,:*_~'" or an entity-like "&name;".
func autolinkDelim(data string, end int) int {
	opening := strings.Count(data[:end], "(")
	closing := strings.Count(data[:end], ")")
	for end > 0 {
		switch data[end-1] {
		case ')':
			if closing <= opening {
				return end
			}
			closing--
			end--
		case '?', '!', '.', ',', ':', '*', '_', '~', '\'', '"':
			end--
		case ';':
			at := end - 2
			for at > 0 && isASCIILetter(data[at]) {
				at--
			}
			if at < end-2 && data[at] == '&' {
				end = at
			} else {
				end--
			}
		default:
			return end
		}
	}
	return end
}

// isHostChar is the extension's is_valid_hostchar: s starts with a valid UTF-8 character that is neither
// white space nor punctuation as cmark-gfm classes them.
func isHostChar(s string) bool {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && n <= 1 {
		return false
	}
	return !isCmarkUnicodeSpace(r) && !isCmarkPunct(r)
}

// isCmarkSpace is cmark_isspace.
func isCmarkSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// isCmarkUnicodeSpace is cmark_utf8proc_is_space.
func isCmarkUnicodeSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\f', '\r', ' ', 0xA0, 0x1680, 0x202F, 0x205F, 0x3000:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// isCmarkPunct is cmark_utf8proc_is_punctuation: ASCII's P and S categories, and [cmarkPunct] beyond ASCII.
func isCmarkPunct(r rune) bool {
	if r < utf8.RuneSelf {
		return unicode.IsPunct(r) || unicode.IsSymbol(r)
	}
	return unicode.Is(cmarkPunct, r)
}

// cmarkPunct is the punctuation beyond ASCII of cmark_utf8proc_is_punctuation in cmark-gfm 0.29.0.gfm.14
// (commit 7fe8904e), a fixed table that differs from the Unicode release Go's tables follow.
var cmarkPunct = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0x00a1, 0x00a1, 1},
		{0x00a7, 0x00a7, 1},
		{0x00ab, 0x00ab, 1},
		{0x00b6, 0x00b7, 1},
		{0x00bb, 0x00bb, 1},
		{0x00bf, 0x00bf, 1},
		{0x037e, 0x037e, 1},
		{0x0387, 0x0387, 1},
		{0x055a, 0x055f, 1},
		{0x0589, 0x058a, 1},
		{0x05be, 0x05be, 1},
		{0x05c0, 0x05c0, 1},
		{0x05c3, 0x05c3, 1},
		{0x05c6, 0x05c6, 1},
		{0x05f3, 0x05f4, 1},
		{0x0609, 0x060a, 1},
		{0x060c, 0x060d, 1},
		{0x061b, 0x061b, 1},
		{0x061e, 0x061f, 1},
		{0x066a, 0x066d, 1},
		{0x06d4, 0x06d4, 1},
		{0x0700, 0x070d, 1},
		{0x07f7, 0x07f9, 1},
		{0x0830, 0x083e, 1},
		{0x085e, 0x085e, 1},
		{0x0964, 0x0965, 1},
		{0x0970, 0x0970, 1},
		{0x0af0, 0x0af0, 1},
		{0x0df4, 0x0df4, 1},
		{0x0e4f, 0x0e4f, 1},
		{0x0e5a, 0x0e5b, 1},
		{0x0f04, 0x0f12, 1},
		{0x0f14, 0x0f14, 1},
		{0x0f3a, 0x0f3d, 1},
		{0x0f85, 0x0f85, 1},
		{0x0fd0, 0x0fd4, 1},
		{0x0fd9, 0x0fda, 1},
		{0x104a, 0x104f, 1},
		{0x10fb, 0x10fb, 1},
		{0x1360, 0x1368, 1},
		{0x1400, 0x1400, 1},
		{0x166d, 0x166e, 1},
		{0x169b, 0x169c, 1},
		{0x16eb, 0x16ed, 1},
		{0x1735, 0x1736, 1},
		{0x17d4, 0x17d6, 1},
		{0x17d8, 0x17da, 1},
		{0x1800, 0x180a, 1},
		{0x1944, 0x1945, 1},
		{0x1a1e, 0x1a1f, 1},
		{0x1aa0, 0x1aa6, 1},
		{0x1aa8, 0x1aad, 1},
		{0x1b5a, 0x1b60, 1},
		{0x1bfc, 0x1bff, 1},
		{0x1c3b, 0x1c3f, 1},
		{0x1c7e, 0x1c7f, 1},
		{0x1cc0, 0x1cc7, 1},
		{0x1cd3, 0x1cd3, 1},
		{0x2010, 0x2027, 1},
		{0x2030, 0x2043, 1},
		{0x2045, 0x2051, 1},
		{0x2053, 0x205e, 1},
		{0x207d, 0x207e, 1},
		{0x208d, 0x208e, 1},
		{0x2308, 0x230b, 1},
		{0x2329, 0x232a, 1},
		{0x2768, 0x2775, 1},
		{0x27c5, 0x27c6, 1},
		{0x27e6, 0x27ef, 1},
		{0x2983, 0x2998, 1},
		{0x29d8, 0x29db, 1},
		{0x29fc, 0x29fd, 1},
		{0x2cf9, 0x2cfc, 1},
		{0x2cfe, 0x2cff, 1},
		{0x2d70, 0x2d70, 1},
		{0x2e00, 0x2e2e, 1},
		{0x2e30, 0x2e42, 1},
		{0x3001, 0x3003, 1},
		{0x3008, 0x3011, 1},
		{0x3014, 0x301f, 1},
		{0x3030, 0x3030, 1},
		{0x303d, 0x303d, 1},
		{0x30a0, 0x30a0, 1},
		{0x30fb, 0x30fb, 1},
		{0xa4fe, 0xa4ff, 1},
		{0xa60d, 0xa60f, 1},
		{0xa673, 0xa673, 1},
		{0xa67e, 0xa67e, 1},
		{0xa6f2, 0xa6f7, 1},
		{0xa874, 0xa877, 1},
		{0xa8ce, 0xa8cf, 1},
		{0xa8f8, 0xa8fa, 1},
		{0xa92e, 0xa92f, 1},
		{0xa95f, 0xa95f, 1},
		{0xa9c1, 0xa9cd, 1},
		{0xa9de, 0xa9df, 1},
		{0xaa5c, 0xaa5f, 1},
		{0xaade, 0xaadf, 1},
		{0xaaf0, 0xaaf1, 1},
		{0xabeb, 0xabeb, 1},
		{0xfd3e, 0xfd3f, 1},
		{0xfe10, 0xfe19, 1},
		{0xfe30, 0xfe52, 1},
		{0xfe54, 0xfe61, 1},
		{0xfe63, 0xfe63, 1},
		{0xfe68, 0xfe68, 1},
		{0xfe6a, 0xfe6b, 1},
		{0xff01, 0xff03, 1},
		{0xff05, 0xff0a, 1},
		{0xff0c, 0xff0f, 1},
		{0xff1a, 0xff1b, 1},
		{0xff1f, 0xff20, 1},
		{0xff3b, 0xff3d, 1},
		{0xff3f, 0xff3f, 1},
		{0xff5b, 0xff5b, 1},
		{0xff5d, 0xff5d, 1},
		{0xff5f, 0xff65, 1},
	},
	R32: []unicode.Range32{
		{0x10100, 0x10102, 1},
		{0x1039f, 0x1039f, 1},
		{0x103d0, 0x103d0, 1},
		{0x1056f, 0x1056f, 1},
		{0x10857, 0x10857, 1},
		{0x1091f, 0x1091f, 1},
		{0x1093f, 0x1093f, 1},
		{0x10a50, 0x10a58, 1},
		{0x10a7f, 0x10a7f, 1},
		{0x10af0, 0x10af6, 1},
		{0x10b39, 0x10b3f, 1},
		{0x10b99, 0x10b9c, 1},
		{0x11047, 0x1104d, 1},
		{0x110bb, 0x110bc, 1},
		{0x110be, 0x110c1, 1},
		{0x11140, 0x11143, 1},
		{0x11174, 0x11175, 1},
		{0x111c5, 0x111c8, 1},
		{0x111cd, 0x111cd, 1},
		{0x11238, 0x1123d, 1},
		{0x114c6, 0x114c6, 1},
		{0x115c1, 0x115c9, 1},
		{0x11641, 0x11643, 1},
		{0x12470, 0x12474, 1},
		{0x16a6e, 0x16a6f, 1},
		{0x16af5, 0x16af5, 1},
		{0x16b37, 0x16b3b, 1},
		{0x16b44, 0x16b44, 1},
		{0x1bc9f, 0x1bc9f, 1},
	},
	LatinOffset: 6,
}
