// Command fixtures scans captured envelopes for data that must not reach
// the repository and promotes clean captures to fixtures/envelopes.
// Development only.
package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const usage = `usage:
  fixtures scan [dir]                 (default fixtures/_captured)
  fixtures promote [-from dir] [-to dir]`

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
		_ = fl.Parse(os.Args[2:])
		ok, err = promote(os.Stdout, *from, *to)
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

// promote copies, byte for byte, every scenario under from/<sdk>/<version>/
// to to/<sdk>/<version>/<scenario>[-n].envelope, refusing if the scan finds
// anything blocking. Captures of the "unsorted" scenario are never promoted.
func promote(w io.Writer, from, to string) (bool, error) {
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

	for _, dir := range slices.Sorted(maps.Keys(groups)) {
		rel, _ := filepath.Rel(from, dir)
		sdkVersion, scenario := filepath.Dir(rel), filepath.Base(rel)
		dest := filepath.Join(to, sdkVersion)
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return false, err
		}
		if err := removeScenario(dest, scenario); err != nil {
			return false, err
		}

		envelopes := groups[dir]
		for i, src := range envelopes {
			name := scenario
			if len(envelopes) > 1 {
				name = fmt.Sprintf("%s-%d", scenario, i+1)
			}
			target := filepath.Join(dest, name+".envelope")
			if err := copyFile(src, target); err != nil {
				return false, err
			}
			if err := copyFile(metaPath(src), filepath.Join(dest, name+".meta.json")); err != nil && !os.IsNotExist(err) {
				return false, err
			}
			fmt.Fprintf(w, "promoted %s -> %s\n", src, target)
		}
	}
	return true, nil
}

func metaPath(envelope string) string {
	return strings.TrimSuffix(envelope, ".envelope") + ".meta.json"
}

// removeScenario deletes an earlier promotion of the scenario, so a new
// capture with fewer envelopes leaves no stale numbered files behind.
func removeScenario(dir, scenario string) error {
	own := regexp.MustCompile(`^` + regexp.QuoteMeta(scenario) + `(-\d+)?\.(envelope|meta\.json)$`)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if own.MatchString(e.Name()) {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}
