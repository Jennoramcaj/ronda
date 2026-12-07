package main

import (
	"bytes"
	"math"
	"net"
	"regexp"
	"strings"
)

type severity int

const (
	warning severity = iota
	blocking
)

func (s severity) String() string {
	if s == blocking {
		return "BLOCK"
	}
	return "WARN"
}

type finding struct {
	File      string
	Line, Col int
	Severity  severity
	Rule      string
	Match     string
}

type hit struct {
	col  int
	text string
}

type rule struct {
	name     string
	severity severity
	find     func(line string) []hit
}

// Values that SDKs or the recorder put in place of a secret.
var placeholders = map[string]bool{"public": true, "REDACTED": true, "[Filtered]": true, "[filtered]": true, "[redacted]": true}

var (
	urlCredentials = regexp.MustCompile(`https?:\\?/\\?/([^@"\s/\\:]+)(?::[^@"\s/\\]*)?@`)
	publicKeyField = regexp.MustCompile(`"public_key"\s*:\s*"([^"]*)"`)
	sentryKeyParam = regexp.MustCompile(`sentry_key=([^&,\s"\\]+)`)
	email          = regexp.MustCompile(`[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,})\b`)
	headerField    = regexp.MustCompile(`(?i)"(cookie|authorization|set-cookie)"\s*:\s*(?:\[\s*)?"([^"]*)"`)
	headerPair     = regexp.MustCompile(`(?i)\[\s*"(cookie|authorization|set-cookie)"\s*,\s*"([^"]*)"`)
	ipv4           = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}`)
	ipv6           = regexp.MustCompile(`[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}`)
	jwt            = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)
	bearer         = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	secretField    = regexp.MustCompile(`(?i)"([^"]*(?:token|secret|password|passwd|api_?key|access_?key)[^"]*)"\s*:\s*"([^"]{16,})"`)
	userPath       = regexp.MustCompile(`\\?/(?:Users|home)\\?/[A-Za-z0-9._-]+`)
	mdnsHost       = regexp.MustCompile(`(?i)[a-z0-9-]+(?:\.[a-z0-9-]+)*\.local\b`)
)

var allowedNets = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{
		"127.0.0.0/8", "::1/128", "0.0.0.0/32", "::/128",
		"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32",
		// The Android emulator's alias for the host's loopback.
		"10.0.2.2/32",
	} {
		_, n, _ := net.ParseCIDR(cidr)
		nets = append(nets, n)
	}
	return nets
}()

func allowedIP(ip net.IP) bool {
	for _, n := range allowedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// standalone rejects candidates glued to other tokens: PHP static calls
// ("Pipeline::carry"), longer numbers, and product versions ("Chrome/143.0.0.0").
// A preceding "//" is fine: that is a URL host.
func standalone(line string, start, end int, v6 bool) bool {
	if start > 0 {
		b := line[start-1]
		if isWordByte(b) || b == '.' || b == '\\' || (v6 && b == ':') {
			return false
		}
		if b == '/' && start > 1 && line[start-2] != '/' && line[start-2] != '\\' {
			return false
		}
	}
	if end < len(line) {
		b := line[end]
		if isWordByte(b) || b == '.' || (v6 && b == ':') {
			return false
		}
	}
	return true
}

// ponytail: line-based, so a dotted quad counts as a version only when it is
// the whole value of a key naming a package ("vendor/name") or a version.
// A real IP stored under such a key would slip through.
var versionPair = regexp.MustCompile(`"([^"]*)"\s*:\s*"$`)

func versionValue(line string, start, end int) bool {
	if end >= len(line) || line[end] != '"' {
		return false
	}
	m := versionPair.FindStringSubmatch(line[:start])
	return m != nil && (strings.Contains(m[1], "/") || strings.Contains(strings.ToLower(m[1]), "version"))
}

// submatchHits reports group g of every match whose value fails ok.
func submatchHits(re *regexp.Regexp, g int, line string, ok func(string) bool) []hit {
	var hits []hit
	for _, m := range re.FindAllStringSubmatchIndex(line, -1) {
		if v := line[m[2*g]:m[2*g+1]]; !ok(v) {
			hits = append(hits, hit{m[0], line[m[0]:m[1]]})
		}
	}
	return hits
}

func matchHits(re *regexp.Regexp, line string) []hit {
	var hits []hit
	for _, m := range re.FindAllStringIndex(line, -1) {
		hits = append(hits, hit{m[0], line[m[0]:m[1]]})
	}
	return hits
}

func isPlaceholder(v string) bool { return placeholders[v] }

var rules = []rule{
	{"dsn-key", blocking, func(line string) []hit {
		hits := submatchHits(urlCredentials, 1, line, isPlaceholder)
		hits = append(hits, submatchHits(publicKeyField, 1, line, isPlaceholder)...)
		return append(hits, submatchHits(sentryKeyParam, 1, line, isPlaceholder)...)
	}},
	{"email", blocking, func(line string) []hit {
		var hits []hit
		for _, h := range submatchHits(email, 1, line, func(domain string) bool { return strings.EqualFold(domain, "example.com") }) {
			// URL credentials ("http://public@host") belong to dsn-key.
			if h.col == 0 || line[h.col-1] != '/' {
				hits = append(hits, h)
			}
		}
		return hits
	}},
	{"auth-header", blocking, func(line string) []hit {
		ok := func(v string) bool { return v == "" || isPlaceholder(v) }
		return append(submatchHits(headerField, 2, line, ok), submatchHits(headerPair, 2, line, ok)...)
	}},
	{"ip-address", blocking, func(line string) []hit {
		var hits []hit
		for _, re := range []*regexp.Regexp{ipv4, ipv6} {
			for _, m := range re.FindAllStringIndex(line, -1) {
				text := line[m[0]:m[1]]
				if !standalone(line, m[0], m[1], re == ipv6) || versionValue(line, m[0], m[1]) {
					continue
				}
				if ip := net.ParseIP(text); ip != nil && !allowedIP(ip) {
					hits = append(hits, hit{m[0], text})
				}
			}
		}
		return hits
	}},
	{"token", blocking, func(line string) []hit {
		hits := append(matchHits(jwt, line), matchHits(bearer, line)...)
		return append(hits, submatchHits(secretField, 2, line, func(v string) bool {
			return isPlaceholder(v) || entropy(v) < 3.5
		})...)
	}},
	{"user-path", blocking, func(line string) []hit {
		// An absolute path, not a URL path: "example.com/home/x" has a host before it.
		var hits []hit
		for _, h := range matchHits(userPath, line) {
			if h.col == 0 || !isWordByte(line[h.col-1]) && line[h.col-1] != '.' {
				hits = append(hits, h)
			}
		}
		return hits
	}},
	{"hostname", blocking, func(line string) []hit { return matchHits(mdnsHost, line) }},
}

// hostnameRule blocks the name of the machine running the scan, in any field.
func hostnameRule(hostname string) rule {
	var names []string
	if hostname != "" && hostname != "localhost" {
		names = append(names, hostname)
	}
	if short, _, ok := strings.Cut(hostname, "."); ok && len(short) >= 3 {
		names = append(names, short)
	}
	return rule{"hostname", blocking, func(line string) []hit {
		lower := strings.ToLower(line)
		for _, name := range names {
			if i := strings.Index(lower, strings.ToLower(name)); i >= 0 {
				return []hit{{i, line[i : i+len(name)]}}
			}
		}
		return nil
	}}
}

// entropy returns the Shannon entropy of s in bits per character.
func entropy(s string) float64 {
	counts := map[rune]float64{}
	for _, r := range s {
		counts[r]++
	}
	n := float64(len([]rune(s)))
	var h float64
	for _, c := range counts {
		p := c / n
		h -= p * math.Log2(p)
	}
	return h
}

func scanBytes(file string, data []byte, rules []rule) []finding {
	var findings []finding
	for i, line := range bytes.Split(data, []byte("\n")) {
		for _, r := range rules {
			for _, h := range r.find(string(line)) {
				findings = append(findings, finding{file, i + 1, h.col + 1, r.severity, r.name, truncate(h.text, 60)})
			}
		}
	}
	return findings
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
