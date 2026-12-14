// Command fixtures scans captured envelopes for data that must not reach
// the repository and promotes clean captures to fixtures/envelopes.
// Development only.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ronda/telemetry/envelope"
)

const usage = `usage:
  fixtures scan [dir]                 (default fixtures/_captured)
  fixtures promote [-from dir] [-to dir] [--all]`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	var err error
	var ok bool
	switch os.Args[1] {
	case "scan":
		dir := "fixtures/_captured"
		if len(os.Args) > 2 {
			dir = os.Args[2]
		}
		ok, err = scan(os.Stdout, dir)
	case "promote":
		fl := flag.NewFlagSet("promote", flag.ExitOnError)
		from := fl.String("from", "fixtures/_captured", "captured envelopes")
		to := fl.String("to", "fixtures/envelopes", "promoted fixtures")
		all := fl.Bool("all", false, "promote every envelope, numbered by arrival, not the largest per item set")
		_ = fl.Parse(os.Args[2:])
		ok, err = promote(os.Stdout, *from, *to, *all)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !ok {
		os.Exit(1)
	}
}

// scan prints every finding under dir and reports whether none is blocking.
func scan(w io.Writer, dir string) (bool, error) {
	files, err := captureFiles(dir)
	if err != nil {
		return false, err
	}
	return report(w, files)
}

func report(w io.Writer, files []string) (bool, error) {
	active := slices.Clone(rules)
	if host, err := os.Hostname(); err == nil && host != "" && host != "localhost" {
		active = append(active, hostnameRule(host))
	}

	var blockers, warnings int
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return false, err
		}
		for _, fd := range scanBytes(f, data, active) {
			fmt.Fprintf(w, "%s:%d:%d: %s %s: %s\n", fd.File, fd.Line, fd.Col, fd.Severity, fd.Rule, fd.Match)
			if fd.Severity == blocking {
				blockers++
			} else {
				warnings++
			}
		}
	}
	fmt.Fprintf(w, "scanned %d files: %d blocking, %d warnings\n", len(files), blockers, warnings)
	return blockers == 0, nil
}

func captureFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (strings.HasSuffix(path, ".envelope") || strings.HasSuffix(path, ".meta.json")) {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

// promote copies, byte for byte, the captures under from/<sdk>/<version>/<scenario>/
// to to/<sdk>/<version>/, refusing if the scan finds anything blocking. For each
// scenario it keeps the largest envelope per item set, named <scenario>-<types>
// (and per transaction op, queue job attempt and check-in status, see pickEnvelopes);
// with all it keeps every envelope as <scenario>[-n] in arrival order. Captures of
// the "unsorted" scenario are never promoted.
//
// ponytail: each promoted <sdk>/<version> directory is replaced as a whole, so a
// partial capture drops the other scenarios of that version (git shows it).
// Per-scenario removal needs names that cannot collide ("pageload-" vs
// "pageload-stream-").
func promote(w io.Writer, from, to string, all bool) (bool, error) {
	scenarios, err := filepath.Glob(filepath.Join(from, "*", "*", "*"))
	if err != nil {
		return false, err
	}

	var files []string
	groups := map[string][]string{}
	for _, dir := range scenarios {
		if filepath.Base(dir) == "unsorted" {
			continue
		}
		envelopes, err := filepath.Glob(filepath.Join(dir, "*.envelope"))
		if err != nil {
			return false, err
		}
		if len(envelopes) == 0 {
			continue
		}
		slices.Sort(envelopes) // names start with timestamp and sequence: arrival order
		groups[dir] = envelopes
		for _, e := range envelopes {
			files = append(files, e)
			if _, err := os.Stat(metaPath(e)); err == nil {
				files = append(files, metaPath(e))
			}
		}
	}

	clean, err := report(w, files)
	if err != nil || !clean {
		fmt.Fprintln(w, "not promoting: fix the blocking findings first")
		return false, err
	}

	cleared := map[string]bool{}
	for _, dir := range slices.Sorted(maps.Keys(groups)) {
		rel, _ := filepath.Rel(from, dir)
		sdkVersion, scenario := filepath.Dir(rel), filepath.Base(rel)
		dest := filepath.Join(to, sdkVersion)
		if !cleared[dest] {
			if err := os.RemoveAll(dest); err != nil {
				return false, err
			}
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return false, err
			}
			cleared[dest] = true
		}

		picks, err := pickEnvelopes(scenario, groups[dir], all)
		if err != nil {
			return false, err
		}
		for _, p := range picks {
			target := filepath.Join(dest, p.name+".envelope")
			if err := copyFile(p.src, target); err != nil {
				return false, err
			}
			if err := copyFile(metaPath(p.src), filepath.Join(dest, p.name+".meta.json")); err != nil && !os.IsNotExist(err) {
				return false, err
			}
			fmt.Fprintf(w, "promoted %s -> %s\n", p.src, target)
		}
	}
	return true, nil
}

type pick struct {
	name, src, op string
	status, retry string // of a check_in; of a queue.process transaction
	size          int
}

// pickEnvelopes names the envelopes of one scenario, given in arrival order.
func pickEnvelopes(scenario string, envelopes []string, all bool) ([]pick, error) {
	if all {
		var picks []pick
		for i, src := range envelopes {
			name := scenario
			if len(envelopes) > 1 {
				name = fmt.Sprintf("%s-%d", scenario, i+1)
			}
			picks = append(picks, pick{name: name, src: src})
		}
		return picks, nil
	}

	best := map[string]*pick{}
	for _, src := range envelopes {
		data, err := os.ReadFile(src)
		if err != nil {
			return nil, err
		}
		env, err := envelope.Parse(data, envelope.Limits{MaxItems: len(data) + 1, MaxItemSize: len(data) + 1})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src, err)
		}
		key, types := itemSet(env)
		op, retry := transactionOp(env)
		status := checkInStatus(env)
		key = op + "|" + retry + "|" + status + "|" + key
		if b := best[key]; b == nil {
			best[key] = &pick{scenario + "-" + types, src, op, status, retry, len(data)}
		} else if len(data) > b.size { // ties keep the first to arrive
			b.src, b.size = src, len(data)
		}
	}

	// A scenario whose transactions have different ops, such as a request and the
	// queue job it dispatches, keeps one of each, named after the op; a job tried
	// more than once keeps one transaction per attempt.
	ops, retries := map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, p := range best {
		if ops[p.name] == nil {
			ops[p.name] = map[string]bool{}
		}
		ops[p.name][p.op] = true
		if retries[p.name+p.op] == nil {
			retries[p.name+p.op] = map[string]bool{}
		}
		retries[p.name+p.op][p.retry] = true
	}

	// Sets that differ only by content type share a name: number the later ones.
	var picks []pick
	seen := map[string]int{}
	for _, key := range slices.Sorted(maps.Keys(best)) {
		p := *best[key]
		base := p.name
		if len(ops[base]) > 1 && p.op != "" {
			p.name += "-" + p.op
		}
		if len(retries[base+p.op]) > 1 && p.retry != "" {
			p.name += "-retry" + p.retry
		}
		// Every check-in status is a fixture of its own: in_progress, ok, error.
		if p.status != "" {
			p.name += "-" + p.status
		}
		if seen[p.name]++; seen[p.name] > 1 {
			p.name = fmt.Sprintf("%s-%d", p.name, seen[p.name])
		}
		picks = append(picks, p)
	}
	return picks, nil
}

// itemSet returns the set of item types in env as a grouping key, where span
// and log items also count their content type, and as a file name part.
func itemSet(env *envelope.Envelope) (key, name string) {
	keys, names := map[string]bool{}, map[string]bool{}
	for _, it := range env.Items {
		k := it.Type
		if it.Type == "span" || it.Type == "log" {
			var h struct {
				ContentType string `json:"content_type"`
			}
			_ = json.Unmarshal(it.Header, &h)
			k += ";" + h.ContentType
		}
		keys[k], names[it.Type] = true, true
	}
	if len(names) == 0 {
		return "", "empty"
	}
	return strings.Join(slices.Sorted(maps.Keys(keys)), ","), strings.Join(slices.Sorted(maps.Keys(names)), "+")
}

// transactionOp is the op of the first transaction item of env
// (contexts.trace.op), or "", and the retry count of a queue.process one.
func transactionOp(env *envelope.Envelope) (op, retry string) {
	for _, it := range env.Items {
		if it.Type != "transaction" {
			continue
		}
		var t struct {
			Contexts struct {
				Trace struct {
					Op   string `json:"op"`
					Data struct {
						Retry *int `json:"messaging.message.retry.count"`
					} `json:"data"`
				} `json:"trace"`
			} `json:"contexts"`
		}
		_ = json.Unmarshal(it.Payload, &t)
		op = fileSafe(t.Contexts.Trace.Op)
		if r := t.Contexts.Trace.Data.Retry; op == "queue.process" && r != nil {
			retry = fmt.Sprint(*r)
		}
		return op, retry
	}
	return "", ""
}

// checkInStatus is the status of the first check_in item of env, or "".
func checkInStatus(env *envelope.Envelope) string {
	for _, it := range env.Items {
		if it.Type != "check_in" {
			continue
		}
		var c struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(it.Payload, &c)
		return fileSafe(c.Status)
	}
	return ""
}

func fileSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' {
			return r
		}
		return '-'
	}, strings.ToLower(s))
}

func metaPath(path string) string {
	return strings.TrimSuffix(path, ".envelope") + ".meta.json"
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}
