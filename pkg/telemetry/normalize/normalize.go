// Package normalize turns span descriptions into the stable form that groups
// them (docs/architecture.md, "Traces and performance"): SQL without values, URLs
// and cache keys without ids, and the 64-bit hash of a group.
package normalize

import (
	"cmp"
	"hash/fnv"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxLength bounds a normalized description, which is stored once per group.
const MaxLength = 4 << 10

// SQL replaces every value in a query with ?: string and numeric literals,
// placeholders ($1, :name, ?) and dollar-quoted strings. It drops comments,
// makes spacing uniform, keeps quoted identifiers (`a`, "a", [a]) as they
// are, and compacts IN lists and multi-row VALUES to one element.
func SQL(query string) string {
	var toks []token
	add := func(text string, kind kind, space bool) { toks = append(toks, token{text, kind, space}) }
	space := false // whitespace or a comment before the next token
	for i := 0; i < len(query); {
		c := query[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			space = true
			i++
			continue
		case c == '-' && i+1 < len(query) && query[i+1] == '-':
			end := strings.IndexByte(query[i:], '\n')
			if end < 0 {
				end = len(query) - i
			}
			i += end
			space = true
			continue
		case c == '/' && i+1 < len(query) && query[i+1] == '*':
			if end := strings.Index(query[i+2:], "*/"); end < 0 {
				i = len(query)
			} else {
				i += end + 4
			}
			space = true
			continue
		case c == '\'':
			i = skipQuoted(query, i, '\'')
			add("?", value, space)
		case c == '"' || c == '`':
			end := skipQuoted(query, i, c)
			add(query[i:end], word, space)
			i = end
		case c == '[':
			end := strings.IndexByte(query[i:], ']')
			if end < 0 {
				end = len(query) - i - 1
			}
			add(query[i:i+end+1], word, space)
			i += end + 1
		case c == '$' && i+1 < len(query) && isDigit(query[i+1]):
			for i++; i < len(query) && isDigit(query[i]); i++ {
			}
			add("?", value, space)
		case c == '$':
			// $$...$$ or $tag$...$tag$: Postgres' dollar-quoted strings.
			if end, ok := skipDollar(query, i); ok {
				i = end
				add("?", value, space)
			} else {
				add("$", op, space)
				i++
			}
		case c == ':' && i+1 < len(query) && query[i+1] == ':':
			add("::", joiner, space) // a cast, not a placeholder
			i += 2
		case c == ':' && i+1 < len(query) && isIdentStart(query[i+1]):
			for i++; i < len(query) && isIdent(query[i]); i++ {
			}
			add("?", value, space)
		case c == '?':
			add("?", value, space)
			i++
		case isDigit(c) || c == '.' && i+1 < len(query) && isDigit(query[i+1]) && !afterWord(toks, space):
			i = skipNumber(query, i)
			add("?", value, space)
		case isIdentStart(c) || c >= utf8.RuneSelf:
			start := i
			for i < len(query) && (isIdent(query[i]) || query[i] >= utf8.RuneSelf) {
				i++
			}
			w := query[start:i]
			// N'..', E'..', X'..', B'..': prefixed string literals.
			if len(w) == 1 && i < len(query) && query[i] == '\'' && strings.ContainsAny(w, "nNeExXbB") {
				i = skipQuoted(query, i, '\'')
				add("?", value, space)
				break
			}
			add(w, word, space)
		case c == '(' || c == ')' || c == ',' || c == ';':
			add(string(c), punct, space)
			i++
		case c == '.':
			add(".", joiner, space)
			i++
		default:
			// A run of operator characters is one operator: >=, <>, ||, ->>.
			start := i
			for i < len(query) && strings.IndexByte("=<>!|+-*/%&^~#@", query[i]) >= 0 {
				if query[i] == '-' && i+1 < len(query) && query[i+1] == '-' || query[i] == '/' && i+1 < len(query) && query[i+1] == '*' {
					break
				}
				// "=-5": a sign after an operator starts a value, not a longer operator.
				if i > start && (query[i] == '-' || query[i] == '+') {
					break
				}
				i++
			}
			if i == start {
				i++
			}
			add(query[start:i], op, space)
		}
		space = false
	}
	return compact(render(dropUnaryMinus(toks)))
}

type kind int

const (
	word   kind = iota // keywords and identifiers, quoted or not
	value              // ?
	op                 // operators
	punct              // ( ) , ;
	joiner             // . and ::, written without spaces
)

type token struct {
	text  string
	kind  kind
	space bool // whitespace before it in the query
}

// afterWord reports whether a "." right now belongs to a name (t.1, "a".b):
// then it's not the start of a number.
func afterWord(toks []token, space bool) bool {
	return !space && len(toks) > 0 && toks[len(toks)-1].kind == word
}

var unaryContext = map[string]bool{"and": true, "or": true, "not": true, "when": true, "then": true, "else": true,
	"values": true, "select": true, "return": true, "where": true, "by": true, "set": true, "in": true, "between": true}

// dropUnaryMinus removes a minus sign before a value when it can't be a
// subtraction, so "= -5" groups with "= 5". It walks right to left, so a run
// of signs ("- -5") goes in one pass and the result is stable.
func dropUnaryMinus(toks []token) []token {
	out := make([]token, 0, len(toks))
	for i := len(toks) - 1; i >= 0; i-- {
		t := toks[i]
		if t.kind == op && t.text == "-" && len(out) > 0 && out[len(out)-1].kind == value && unaryAfter(toks[:i]) {
			out[len(out)-1].space = t.space
			continue
		}
		out = append(out, t)
	}
	slices.Reverse(out)
	return out
}

func unaryAfter(before []token) bool {
	if len(before) == 0 {
		return true
	}
	prev := before[len(before)-1]
	return prev.kind == op || prev.kind == punct && prev.text != ")" || prev.kind == word && unaryContext[strings.ToLower(prev.text)]
}

// render writes the tokens with uniform spacing: one space between words,
// values and operators; none after "(" or before ")", ",", ";"; none around
// "." and "::". A "(" keeps the space it had, so count(*) and IN (...) read
// as written.
func render(toks []token) string {
	var b strings.Builder
	for i, t := range toks {
		if i > 0 {
			prev := toks[i-1]
			switch {
			case prev.kind == joiner || t.kind == joiner:
			case prev.kind == punct && prev.text == "(":
			case t.kind == punct && t.text != "(":
			case t.kind == punct && t.text == "(" && !t.space && prev.kind == word:
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteString(t.text)
	}
	return b.String()
}

// skipQuoted returns the index after the quoted run starting at i, with the
// quote doubled (”) or escaped with a backslash (MySQL) inside it.
func skipQuoted(s string, i int, quote byte) int {
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			if quote == '\'' {
				j++
			}
		case quote:
			if j+1 < len(s) && s[j+1] == quote {
				j++
				continue
			}
			return j + 1
		}
	}
	return len(s)
}

func skipDollar(s string, i int) (int, bool) {
	j := i + 1
	for j < len(s) && isIdent(s[j]) {
		j++
	}
	if j >= len(s) || s[j] != '$' {
		return 0, false
	}
	tag := s[i : j+1]
	end := strings.Index(s[j+1:], tag)
	if end < 0 {
		return len(s), true
	}
	return j + 1 + end + len(tag), true
}

func skipNumber(s string, i int) int {
	if s[i] == '0' && i+1 < len(s) && (s[i+1] == 'x' || s[i+1] == 'X') {
		i += 2
		for i < len(s) && isHex(s[i]) {
			i++
		}
		return i
	}
	for i < len(s) && (isDigit(s[i]) || s[i] == '.') {
		i++
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			for i = j; i < len(s) && isDigit(s[i]); i++ {
			}
		}
	}
	return i
}

var (
	// A list of only placeholders, as in IN (?, ?, ?), becomes (?); a run of
	// such tuples, as in VALUES (?, ?), (?, ?), becomes the first.
	placeholders = regexp.MustCompile(`(?i)\b(in ?)\(\?(?:, \?)+\)`)
	tuples       = regexp.MustCompile(`(\(\?(?:, \?)*\))(?:, \(\?(?:, \?)*\))+`)
)

func compact(s string) string {
	s = placeholders.ReplaceAllString(s, "${1}(?)")
	s = tuples.ReplaceAllString(s, "$1")
	return truncate(strings.Trim(s, "; "))
}

func isDigit(c byte) bool      { return c >= '0' && c <= '9' }
func isHex(c byte) bool        { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
func isIdentStart(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isIdent(c byte) bool      { return isIdentStart(c) || isDigit(c) }

var (
	uuidSegment = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	hexSegment  = regexp.MustCompile(`^[0-9a-fA-F]{12,}$`)
	dateSegment = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	// An email, its @ maybe percent-encoded.
	emailSegment = regexp.MustCompile(`(?i)^[^@\s/]+(?:@|%40)[^@\s/]+\.[a-z]{2,}$`)
	// Tokens and base64 hashes: long, letters and digits mixed.
	tokenSegment = regexp.MustCompile(`^[A-Za-z0-9_+=-]{20,}$`)
	letter       = regexp.MustCompile(`[A-Za-z]`)
	digit        = regexp.MustCompile(`[0-9]`)
)

// segment replaces a variable path or key segment: emails become {email},
// numbers, UUIDs and long hexadecimal ids {id}, dates {date}, and long tokens
// with letters and digits {token}. An extension stays: 42.json becomes
// {id}.json.
func segment(s string) string {
	if emailSegment.MatchString(s) {
		return "{email}"
	}
	stem, ext := s, ""
	if i := strings.LastIndexByte(s, '.'); i > 0 {
		stem, ext = s[:i], s[i:]
	}
	switch {
	case stem == "":
		return s
	case isNumber(stem), uuidSegment.MatchString(stem), hexSegment.MatchString(stem) && strings.ContainsAny(stem, "0123456789"):
		return "{id}" + ext
	case dateSegment.MatchString(stem):
		return "{date}" + ext
	case tokenSegment.MatchString(stem) && letter.MatchString(stem) && digit.MatchString(stem):
		return "{token}" + ext
	}
	return s
}

func isNumber(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return s != ""
}

// URL drops the query string and fragment and replaces the variable segments
// of the path. A leading method ("GET https://...") stays.
func URL(s string) string {
	method := ""
	if m, rest, ok := strings.Cut(s, " "); ok && isMethod(m) {
		method, s = m+" ", rest
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	prefix, path := "", s
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		j := strings.IndexByte(rest, '/')
		if j < 0 {
			j = len(rest)
		}
		host := rest[:j]
		if at := strings.LastIndexByte(host, '@'); at >= 0 {
			host = host[at+1:] // credentials
		}
		prefix, path = s[:i+3]+host, rest[j:]
	}
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = segment(p)
	}
	return truncate(method + prefix + strings.Join(parts, "/"))
}

func isMethod(s string) bool {
	switch s {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "CONNECT", "TRACE":
		return true
	}
	return false
}

var keySeparators = regexp.MustCompile(`[:/|]`)

// CacheKey replaces the variable segments of a cache key, split on :, / and |.
// Several keys separated by ", " are normalized one by one.
func CacheKey(s string) string {
	keys := strings.Split(s, ", ")
	for k, key := range keys {
		seps := keySeparators.FindAllString(key, -1)
		parts := keySeparators.Split(key, -1)
		var b strings.Builder
		for i, p := range parts {
			b.WriteString(segment(p))
			if i < len(seps) {
				b.WriteString(seps[i])
			}
		}
		keys[k] = b.String()
	}
	return truncate(strings.Join(keys, ", "))
}

// IsQuery tells whether a span op is a database query: db and db.*, but not
// db.transaction (begin and commit).
func IsQuery(op string) bool {
	return (op == "db" || strings.HasPrefix(op, "db.")) && op != "db.transaction"
}

// Description normalizes the description of a span by its op: SQL for
// database queries, URLs for outgoing requests and resources, keys for cache
// operations. Other descriptions are only cut to MaxLength.
func Description(op, description string) string {
	switch {
	case op == "db.transaction":
		return truncate(description)
	case strings.HasPrefix(op, "db"):
		return SQL(description)
	case strings.HasPrefix(op, "http.") || strings.HasPrefix(op, "resource."):
		return URL(description)
	case strings.HasPrefix(op, "cache."):
		return CacheKey(description)
	}
	return truncate(description)
}

// GroupHash identifies a group of spans: the FNV-1a 64 hash of the op, the
// normalized description and, for a query, its connection (the database), as
// the signed integer Postgres stores in a bigint. Without a connection the
// hash is the op's and the description's alone. It is never 0, the group of
// the spans past a project's group limit.
func GroupHash(op, normalized, connection string) int64 {
	h := fnv.New64a()
	h.Write([]byte(op))
	h.Write([]byte{0})
	h.Write([]byte(normalized))
	if connection != "" {
		h.Write([]byte{0})
		h.Write([]byte(connection))
	}
	return cmp.Or(int64(h.Sum64()), 1)
}

func truncate(s string) string {
	if len(s) <= MaxLength {
		return s
	}
	cut := MaxLength
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
