// Package generator sends function signatures to an LLM and receives
// structured test inputs. The LLM generates inputs only — never predicted outputs.
package generator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"goautotest/internal/analysis"
)

// TestCase represents a single test case with named inputs.
type TestCase struct {
	Name   string         `json:"name"`
	Inputs map[string]any `json:"inputs"`
	Skip   string         `json:"skip,omitempty"` // reason to skip, if any
}

// InputGenerator generates test inputs for a function.
type InputGenerator interface {
	GenerateInputs(ctx context.Context, fn analysis.FuncInfo) ([]TestCase, error)
	Name() string
}

// parseTestCases extracts test cases from an LLM response string.
func parseTestCases(responseText string) ([]TestCase, error) {
	if responseText == "" {
		return nil, fmt.Errorf("empty response from LLM")
	}

	jsonStr := extractJSON(responseText)
	var cases []TestCase
	if err := json.Unmarshal([]byte(jsonStr), &cases); err != nil {
		return nil, fmt.Errorf("parsing response JSON: %w\nRaw response:\n%s", err, responseText)
	}

	return cases, nil
}

// buildPrompt creates the prompt for adversarial input generation.
func buildPrompt(fn analysis.FuncInfo) string {
	var b strings.Builder

	b.WriteString(`You are generating test inputs for a Go function. Your job is to pick INPUTS ONLY.
Do NOT predict or guess the function's output. The test framework will record actual outputs separately.

Focus on:
- Boundary conditions (zero values, empty strings, nil, max values, off-by-one)
- Adversarial inputs (malformed data, injection attempts, unicode edge cases)
- Spec edge cases (valid-but-unusual values per the function's implied contract)
- Error-triggering inputs (values likely to cause validation failures or errors)
- Happy path (at least 1-2 normal, realistic inputs)

`)

	b.WriteString("## Function Signature\n\n```go\n")
	if fn.Receiver != nil {
		if fn.Receiver.Pointer {
			fmt.Fprintf(&b, "func (r *%s) ", fn.Receiver.TypeName)
		} else {
			fmt.Fprintf(&b, "func (r %s) ", fn.Receiver.TypeName)
		}
	} else {
		b.WriteString("func ")
	}
	b.WriteString(fn.Name)
	b.WriteString("(")
	for i, p := range fn.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		if p.Name != "" {
			fmt.Fprintf(&b, "%s %s", p.Name, p.TypeStr)
		} else {
			b.WriteString(p.TypeStr)
		}
	}
	b.WriteString(")")
	if len(fn.Results) > 0 {
		b.WriteString(" (")
		for i, r := range fn.Results {
			if i > 0 {
				b.WriteString(", ")
			}
			if r.Name != "" {
				fmt.Fprintf(&b, "%s %s", r.Name, r.TypeStr)
			} else {
				b.WriteString(r.TypeStr)
			}
		}
		b.WriteString(")")
	}
	b.WriteString("\n```\n\n")

	if fn.Doc != "" {
		b.WriteString("## Documentation\n\n")
		b.WriteString(fn.Doc)
		b.WriteString("\n\n")
	}

	b.WriteString("## Parameter Details\n\n")
	for _, p := range fn.Params {
		if p.TypeStr == "context.Context" {
			continue // Skip context params
		}
		fmt.Fprintf(&b, "- `%s` (type: `%s`, kind: %s)\n", p.Name, p.TypeStr, p.Kind)
	}

	b.WriteString(`

## Response Format

Respond with ONLY a JSON array. Each element must have:
- "name": short descriptive test case name (snake_case)
- "inputs": object mapping parameter names to values

CRITICAL: Output must be valid, parseable JSON. Rules:
- All string values must be literal JSON strings. NO code expressions like "a".repeat(N).
- If you need a long string, write it out literally (e.g., "aaaaaaaaaa") or keep it short.
- NO JavaScript, NO Python, NO code of any kind in the JSON.
- NO trailing commas, NO comments.

For parameters of type context.Context, omit them (the test harness injects context.Background()).
For parameters of type testing.T or *testing.T, omit them (injected by the test harness).
For struct types, provide JSON objects matching the struct fields.
For pointer types, provide the pointed-to value (null for nil pointer).
For slice types, provide JSON arrays.
For interface types, provide null (the test will handle mock setup).

Generate 5-10 test cases. Respond with ONLY the JSON array, no explanation.

Example response format:
` + "```json\n" + `[
  {"name": "empty_input", "inputs": {"s": ""}},
  {"name": "valid_basic", "inputs": {"s": "hello"}},
  {"name": "unicode", "inputs": {"s": "日本語"}},
  {"name": "long_string", "inputs": {"s": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}
]
` + "```\n")

	return b.String()
}

// extractJSON finds JSON array content, handling optional markdown code fences.
func extractJSON(s string) string {
	s = strings.TrimSpace(s)

	// Strip markdown code fences
	if strings.HasPrefix(s, "```") {
		lines := strings.SplitN(s, "\n", 2)
		if len(lines) > 1 {
			s = lines[1]
		}
		if idx := strings.LastIndex(s, "```"); idx >= 0 {
			s = s[:idx]
		}
	}

	s = strings.TrimSpace(s)

	// Find the JSON array
	start := strings.Index(s, "[")
	end := strings.LastIndex(s, "]")
	if start >= 0 && end > start {
		return s[start : end+1]
	}

	return s
}
