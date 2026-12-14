package mcp

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text from the monitored apps is hostile by construction
// (docs/architecture.md, "Contenuti non affidabili"): it leaves only between
// <sdk-data> and </sdk-data>, with what could break out of them neutralized.

// delimiter matches what could read as a delimiter: a "<" (or a fullwidth or
// small one) followed, past anything but letters and digits, by "sdk" in any
// case or width. A model reading "<\u00a0/sdk\u2011data>" sees a tag too.
var delimiter = regexp.MustCompile(`(?i)[<\x{FF1C}\x{FE64}][^\p{L}\p{N}]{0,32}[s\x{FF53}\x{FF33}][d\x{FF44}\x{FF24}][k\x{FF4B}\x{FF2B}]`)

// neutralize makes s safe inside the delimiters: control and Unicode format
// characters (bidi overrides, zero-width) become U+FFFD, except newlines and
// tabs in a block; on one line, line breaks become spaces; a sequence that
// imitates a delimiter has its "<" replaced by "‹"; invalid UTF-8 becomes
// U+FFFD.
func neutralize(s string, block bool) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if block {
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case block && (r == '\n' || r == '\t'):
			return r
		case !block && (r == '\n' || r == '\r' || r == '\t' || r == '\u2028' || r == '\u2029'):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029':
			return '\uFFFD'
		}
		return r
	}, s)
	return delimiter.ReplaceAllStringFunc(s, func(m string) string {
		_, size := utf8.DecodeRuneInString(m)
		return "‹" + m[size:]
	})
}

// sdkText is one line of text from an SDK, delimited.
func sdkText(s string) string {
	return "<sdk-data>" + neutralize(s, false) + "</sdk-data>"
}

// sdkBlock is lines of text from an SDK, delimited, on lines of their own.
func sdkBlock(s string) string {
	return "<sdk-data>\n" + strings.TrimRight(neutralize(s, true), "\n") + "\n</sdk-data>"
}

// clip cuts s to n bytes on a rune boundary, with "…" when it cut.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
