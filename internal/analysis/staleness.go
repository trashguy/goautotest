package analysis

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// StalenessResult describes which functions need regeneration.
type StalenessResult struct {
	Fresh   []FuncInfo // signature matches existing test
	Stale   []FuncInfo // signature changed since test was generated
	Missing []FuncInfo // no test file exists
}

// CheckStaleness compares current function signatures against the
// goautotest:signature hashes embedded in existing test files.
func CheckStaleness(pkg PackageInfo) StalenessResult {
	// Scan all *_autotest_test.go files in the package directory for signature hashes
	existingHashes := scanSignatureHashes(pkg.Dir)

	var result StalenessResult
	for _, fn := range pkg.Functions {
		testName := fn.TestFuncName()
		// Look for the test file: <lowercase_qualname>_autotest_test.go
		expectedFile := strings.ToLower(fn.QualifiedName()) + "_autotest_test.go"

		existingHash, found := existingHashes[expectedFile]
		if !found {
			result.Missing = append(result.Missing, fn)
		} else if existingHash != fn.SignatureHash {
			result.Stale = append(result.Stale, fn)
		} else {
			_ = testName // used for reporting
			result.Fresh = append(result.Fresh, fn)
		}
	}

	return result
}

// scanSignatureHashes reads all *_autotest_test.go files in a directory
// and extracts the goautotest:signature hash from each.
// Returns a map of filename → signature hash.
func scanSignatureHashes(dir string) map[string]string {
	hashes := make(map[string]string)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return hashes
	}

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, "_autotest_test.go") {
			continue
		}

		hash := extractSignatureHash(filepath.Join(dir, name))
		if hash != "" {
			hashes[name] = hash
		}
	}

	return hashes
}

// extractSignatureHash reads the first few lines of a file looking for
// the "// goautotest:signature <hash>" comment.
func extractSignatureHash(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for i := 0; i < 5 && scanner.Scan(); i++ {
		line := scanner.Text()
		if strings.HasPrefix(line, "// goautotest:signature ") {
			return strings.TrimPrefix(line, "// goautotest:signature ")
		}
	}
	return ""
}

// HasTestFiles checks if any *_autotest_test.go files exist in the directory.
func HasTestFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), "_autotest_test.go") {
			return true
		}
	}
	return false
}
