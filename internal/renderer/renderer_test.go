package renderer

import (
	"github.com/trashguy/goautotest/internal/analysis"
	"github.com/trashguy/goautotest/internal/generator"
	"os"
	"path/filepath"
	"testing"
)

func TestRenderTestFile(t *testing.T) {
	tmpDir := t.TempDir()

	pkg := analysis.PackageInfo{
		Name: "examplepkg",
		Path: "github.com/trashguy/goautotest/testdata/examplepkg",
		Dir:  tmpDir,
	}

	fn := analysis.FuncInfo{
		Package:     "examplepkg",
		PackagePath: "github.com/trashguy/goautotest/testdata/examplepkg",
		PackageDir:  tmpDir,
		Name:        "ParseEmail",
		Params: []analysis.ParamInfo{
			{Name: "raw", TypeStr: "string", Kind: "basic"},
		},
		Results: []analysis.ResultInfo{
			{TypeStr: "*goautotest/testdata/examplepkg.Email"},
			{TypeStr: "error", IsError: true},
		},
		Doc:           "ParseEmail parses an email.\n",
		SignatureHash: "abc123",
	}

	cases := []generator.TestCase{
		{Name: "valid_basic", Inputs: map[string]any{"raw": "user@example.com"}},
		{Name: "empty", Inputs: map[string]any{"raw": ""}},
		{Name: "double_at", Inputs: map[string]any{"raw": "@@"}},
	}

	r := New()
	if err := r.RenderTestFile(pkg, fn, cases); err != nil {
		t.Fatalf("RenderTestFile: %v", err)
	}

	outFile := filepath.Join(tmpDir, "parseemail_autotest_test.go")
	content, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("reading output: %v", err)
	}

	t.Logf("Generated test file:\n%s", content)

	// Basic sanity checks
	s := string(content)
	checks := []string{
		"package examplepkg",
		"TestAutotest_ParseEmail",
		"goautotest:signature abc123",
		`"valid_basic"`,
		`"empty"`,
		"snapshot.Match",
		"json.Unmarshal",
	}
	for _, want := range checks {
		if !contains(s, want) {
			t.Errorf("output missing %q", want)
		}
	}
}

func TestRenderWithContext(t *testing.T) {
	tmpDir := t.TempDir()

	pkg := analysis.PackageInfo{
		Name: "examplepkg",
		Path: "github.com/trashguy/goautotest/testdata/examplepkg",
		Dir:  tmpDir,
	}

	fn := analysis.FuncInfo{
		Package:     "examplepkg",
		PackagePath: "github.com/trashguy/goautotest/testdata/examplepkg",
		PackageDir:  tmpDir,
		Name:        "ValidateUser",
		Params: []analysis.ParamInfo{
			{Name: "ctx", TypeStr: "context.Context", Kind: "named"},
			{Name: "req", TypeStr: "github.com/trashguy/goautotest/testdata/examplepkg.UserRequest", Kind: "named"},
		},
		Results: []analysis.ResultInfo{
			{TypeStr: "*goautotest/testdata/examplepkg.UserResponse"},
			{TypeStr: "error", IsError: true},
		},
		SignatureHash: "def456",
	}

	cases := []generator.TestCase{
		{Name: "valid_user", Inputs: map[string]any{"req": map[string]any{"name": "Alice", "email": "a@b.com", "age": 30}}},
		{Name: "empty_name", Inputs: map[string]any{"req": map[string]any{"name": "", "email": "a@b.com", "age": 25}}},
	}

	r := New()
	if err := r.RenderTestFile(pkg, fn, cases); err != nil {
		t.Fatalf("RenderTestFile: %v", err)
	}

	outFile := filepath.Join(tmpDir, "validateuser_autotest_test.go")
	content, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("reading output: %v", err)
	}

	t.Logf("Generated test file:\n%s", content)

	s := string(content)
	checks := []string{
		"context.Background()",
		"UserRequest", // should be stripped from full path
		"json.Unmarshal",
	}
	for _, want := range checks {
		if !contains(s, want) {
			t.Errorf("output missing %q", want)
		}
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsStr(s, substr))
}

func containsStr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
