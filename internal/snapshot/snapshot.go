// Package snapshot provides golden file comparison for generated tests.
//
// In record mode (UPDATE_SNAPSHOTS=true), it writes actual outputs to .snap.json files.
// In test mode (default), it compares actual outputs against the stored snapshots.
package snapshot

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Result wraps a function's return values for snapshot serialization.
type Result struct {
	Values []any  `json:"values,omitempty"`
	Error  string `json:"error,omitempty"`
}

// NewResult creates a Result from return values, treating the last value
// as an error if it implements the error interface.
func NewResult(values ...any) Result {
	r := Result{}
	for i, v := range values {
		if i == len(values)-1 {
			if err, ok := v.(error); ok && err != nil {
				r.Error = err.Error()
				continue
			} else if v == nil && i > 0 {
				// Last value is nil error — skip it
				continue
			}
		}
		r.Values = append(r.Values, v)
	}
	return r
}

// Match compares the actual result against the golden snapshot file.
// If UPDATE_SNAPSHOTS=true, it writes the actual result as the new snapshot.
func Match(t *testing.T, snapDir string, actual Result) {
	t.Helper()

	// Build snapshot path: __snapshots__/<TestName>.snap.json
	dir := filepath.Join(snapDir, "__snapshots__")
	name := sanitizeTestName(t.Name()) + ".snap.json"
	snapPath := filepath.Join(dir, name)

	actualJSON, err := json.MarshalIndent(actual, "", "  ")
	if err != nil {
		t.Fatalf("snapshot: failed to marshal actual result: %v", err)
	}

	if os.Getenv("UPDATE_SNAPSHOTS") == "true" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("snapshot: failed to create dir %s: %v", dir, err)
		}
		if err := os.WriteFile(snapPath, append(actualJSON, '\n'), 0o644); err != nil {
			t.Fatalf("snapshot: failed to write %s: %v", snapPath, err)
		}
		t.Logf("snapshot: recorded %s", snapPath)
		return
	}

	// Compare mode
	expected, err := os.ReadFile(snapPath)
	if err != nil {
		if os.IsNotExist(err) {
			t.Fatalf("snapshot: no golden file at %s\nRun 'goautotest record' to create it.\nActual:\n%s", snapPath, actualJSON)
		}
		t.Fatalf("snapshot: failed to read %s: %v", snapPath, err)
	}

	// Normalize for comparison (re-marshal expected to handle whitespace)
	var expectedObj, actualObj any
	if err := json.Unmarshal(expected, &expectedObj); err != nil {
		t.Fatalf("snapshot: invalid JSON in %s: %v", snapPath, err)
	}
	if err := json.Unmarshal(actualJSON, &actualObj); err != nil {
		t.Fatalf("snapshot: invalid JSON in actual: %v", err)
	}

	expectedNorm, _ := json.MarshalIndent(expectedObj, "", "  ")
	actualNorm, _ := json.MarshalIndent(actualObj, "", "  ")

	if string(expectedNorm) != string(actualNorm) {
		t.Errorf("snapshot mismatch for %s\n\n--- expected (golden)\n%s\n\n+++ actual\n%s\n\nRun 'goautotest record' to update.",
			snapPath, expectedNorm, actualNorm)
	}
}

func sanitizeTestName(name string) string {
	name = strings.ReplaceAll(name, "/", "__")
	name = strings.ReplaceAll(name, " ", "_")
	// Remove characters that are problematic in filenames
	replacer := strings.NewReplacer(
		"<", "", ">", "", ":", "", "\"", "",
		"|", "", "?", "", "*", "",
	)
	return replacer.Replace(name)
}

// SnapshotDir returns the directory to use for snapshots, relative to the
// test file's location. This is called from generated tests.
func SnapshotDir() string {
	// Generated tests pass "." which resolves to the package directory
	// when running go test.
	dir, err := os.Getwd()
	if err != nil {
		panic(fmt.Sprintf("snapshot: cannot get working directory: %v", err))
	}
	return dir
}
