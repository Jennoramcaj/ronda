package event

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

type frame struct {
	module, file, function string
	inApp                  bool
}

// group holds what the fingerprint, the title and the culprit are made of.
type group struct {
	excType, excValue string
	frames            []frame // outermost first, as Sentry sends them
	message, template string
}

func grouping(m map[string]any) group {
	var g group
	if values, ok := path(m, "exception", "values").([]any); ok && len(values) > 0 {
		// The main exception is the last one; earlier ones are its causes.
		if exc, ok := values[len(values)-1].(map[string]any); ok {
			g.excType, g.excValue = str(exc["type"]), str(exc["value"])
			if g.excType == "" && g.excValue == "" {
				g.excType = "Error"
			}
			frames, _ := path(exc, "stacktrace", "frames").([]any)
			for _, f := range frames {
				if fm, ok := f.(map[string]any); ok {
					inApp, _ := fm["in_app"].(bool)
					g.frames = append(g.frames, frame{
						module:   str(fm["module"]),
						file:     normalizeFile(str(fm["filename"])),
						function: normalizeFunction(str(fm["function"])),
						inApp:    inApp,
					})
				}
			}
		}
	}

	switch msg := m["message"].(type) {
	case string:
		g.message = msg
	case map[string]any:
		g.message, g.template = first(str(msg["formatted"]), str(msg["message"])), str(msg["message"])
	}
	if le, ok := m["logentry"].(map[string]any); ok {
		g.template = first(str(le["message"]), g.template)
		g.message = first(str(le["formatted"]), g.message, g.template)
	}
	return g
}

func path(m map[string]any, keys ...string) any {
	var v any = m
	for _, k := range keys {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = obj[k]
	}
	return v
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// parts returns the fingerprint parts: the SDK's, with {{ default }}
// expanded, or the default ones.
func (g group) parts(sdk []string) []string {
	if len(sdk) == 0 {
		return g.defaultParts()
	}
	var parts []string
	for _, p := range sdk {
		if strings.ReplaceAll(p, " ", "") == "{{default}}" {
			parts = append(parts, g.defaultParts()...)
		} else {
			parts = append(parts, p)
		}
	}
	return parts
}

func (g group) defaultParts() []string {
	if g.excType == "" && g.excValue == "" {
		return []string{"message", normalizeMessage(first(g.template, g.message))}
	}
	frames := g.groupingFrames()
	switch {
	case len(frames) == 0:
		return []string{"no-frames", g.excType, normalizeMessage(g.excValue)}
	case minified(frames):
		return []string{"minified", g.excType, normalizeMessage(g.excValue)}
	}
	parts := []string{"exception", g.excType}
	for _, f := range frames {
		parts = append(parts, first(f.module, f.file)+" "+f.function)
	}
	return parts
}

// groupingFrames returns up to 5 innermost in_app frames, or up to 5
// innermost frames when none is in_app.
func (g group) groupingFrames() []frame {
	var app []frame
	for _, f := range g.frames {
		if f.inApp {
			app = append(app, f)
		}
	}
	if len(app) == 0 {
		app = g.frames
	}
	return app[max(0, len(app)-5):]
}

// minified reports a stack from hashed JavaScript bundles whose function
// names carry no meaning: grouping on them would split one error into a new
// issue at every build.
func minified(frames []frame) bool {
	meaningful := 0
	for _, f := range frames {
		if !f.hashedBundle() {
			return false
		}
		name := f.function[strings.LastIndexByte(f.function, '.')+1:]
		if len(name) > 3 && name != "<anonymous>" {
			meaningful++
		}
	}
	return meaningful*2 < len(frames)
}

func (f frame) hashedBundle() bool { return strings.Contains(f.file, hashMarker) }

func (g group) title() string {
	line := func(s string) string {
		s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
		return limit(s, 200)
	}
	switch {
	case g.excType != "" && g.excValue != "":
		return line(g.excType + ": " + g.excValue)
	case g.excType != "":
		return line(g.excType)
	case g.excValue != "":
		return line(g.excValue)
	case g.message != "":
		return line(g.message)
	}
	return "<unlabeled event>"
}

// culprit is the innermost in_app frame, or the innermost frame.
func (g group) culprit() string {
	frames := g.groupingFrames()
	if len(frames) == 0 {
		return ""
	}
	f := frames[len(frames)-1]
	return limit(strings.TrimSpace(first(f.module, f.file)+" in "+f.function), 500)
}

func hash(parts []string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:32]
}

// normalizeFunction drops what changes when unrelated code moves: the
// location inside PHP 8.4 closure names and anonymous class names.
func normalizeFunction(fn string) string {
	if !strings.Contains(fn, "{closure:") {
		return anonymousClass.ReplaceAllString(fn, "class@anonymous$1")
	}
	// One pass: each closure is scanned once, from its start to its brace.
	var b strings.Builder
	b.Grow(len(fn))
	for {
		i := strings.Index(fn, "{closure:")
		if i < 0 {
			b.WriteString(fn)
			break
		}
		b.WriteString(fn[:i])
		b.WriteString("{closure}")
		depth, end := 0, -1
		for j := i; j < len(fn) && end < 0; j++ {
			switch fn[j] {
			case '{':
				depth++
			case '}':
				if depth--; depth == 0 {
					end = j
				}
			}
		}
		if end < 0 {
			break
		}
		fn = fn[end+1:]
	}
	return anonymousClass.ReplaceAllString(b.String(), "class@anonymous$1")
}

var anonymousClass = regexp.MustCompile(`class@anonymous.*?(::|$)`)

// hashMarker replaces a bundle hash in a normalized file name.
const hashMarker = "[hash]"

var (
	urlOrigin  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://[^/]*`)
	bundleHash = regexp.MustCompile(`([.-])([A-Za-z0-9_-]{8,})(\.(?:m|c)?js)$`)
)

// normalizeFile turns a frame file name into a stable, relative one: no URL
// origin, query or fragment, and no bundle hash ("index-Dxyt304R.js" →
// "index-[hash].js").
func normalizeFile(file string) string {
	file = urlOrigin.ReplaceAllString(file, "")
	if i := strings.IndexAny(file, "?#"); i >= 0 {
		file = file[:i]
	}
	if m := bundleHash.FindStringSubmatchIndex(file); m != nil {
		if h := file[m[4]:m[5]]; strings.ContainsAny(h, "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			file = file[:m[4]] + hashMarker + file[m[5]:]
		}
	}
	return file
}

var messagePlaceholders = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+`), "<email>"},
	{regexp.MustCompile(`\?[^\s"'=?]+=[^\s"']*`), "?<query>"},
	{regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`), "<uuid>"},
	{regexp.MustCompile(`\b(?:0x)?[0-9a-fA-F]{8,}\b`), "<hex>"},
	{regexp.MustCompile(`\b\d+(?:\.\d+)?\b`), "<num>"},
}

// normalizeMessage replaces the parts of a message that vary between
// occurrences of the same error.
func normalizeMessage(msg string) string {
	for _, p := range messagePlaceholders {
		msg = p.re.ReplaceAllString(msg, p.with)
	}
	return strings.TrimSpace(msg)
}
