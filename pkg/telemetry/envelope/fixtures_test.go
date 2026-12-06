package envelope

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// productionLimits mirrors docs/architecture.md: 1 MB per item.
var productionLimits = Limits{MaxItems: 1000, MaxItemSize: 1 << 20}

// TestFixturesMeetPhase0Gate parses every promoted fixture and checks the
// phase 0 gate: event and transaction from sentry-laravel and from the
// JavaScript SDK, and client_report from at least one of them.
func TestFixturesMeetPhase0Gate(t *testing.T) {
	root := filepath.Join("..", "..", "..", "fixtures", "envelopes")

	var files []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".envelope") {
			files = append(files, path)
		}
		return nil
	})
	if len(files) == 0 {
		t.Skipf("no fixtures in %s: the phase 0 gate is not met yet (see fixtures/README.md)", root)
	}

	types := map[string]map[string]bool{"laravel": {}, "javascript": {}}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		env, err := Parse(data, productionLimits)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}

		// The directory holds the SDK name: client_report envelopes from the
		// browser SDK have an empty header, so the recorder took the name
		// from the sentry_client query parameter.
		rel, _ := filepath.Rel(root, f)
		var sdk string
		switch name, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); {
		case name == "sentry.php.laravel":
			sdk = "laravel"
		case strings.HasPrefix(name, "sentry.javascript."):
			sdk = "javascript"
		default:
			continue
		}
		for _, it := range env.Items {
			types[sdk][it.Type] = true
		}
	}

	for _, sdk := range []string{"laravel", "javascript"} {
		for _, item := range []string{"event", "transaction"} {
			if !types[sdk][item] {
				t.Errorf("no %s item in the %s fixtures", item, sdk)
			}
		}
	}
	if !types["laravel"]["client_report"] && !types["javascript"]["client_report"] {
		t.Error("no client_report item in the laravel or javascript fixtures")
	}
}
