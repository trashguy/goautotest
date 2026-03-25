// Package generator sends function signatures to an LLM and receives
// structured test inputs. The LLM generates inputs only — never predicted outputs.
package generator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/trashguy/goautotest/internal/analysis"
)

// TestCase represents a single test case with named inputs.
type TestCase struct {
	Name   string         `json:"name"`
	Inputs map[string]any `json:"inputs"`
	Skip   string         `json:"skip,omitempty"` // reason to skip, if any
}

// BatchResult maps function qualified names to their test cases.
type BatchResult map[string][]TestCase

// InputGenerator generates test inputs for functions.
type InputGenerator interface {
	GenerateInputs(ctx context.Context, fn analysis.FuncInfo) ([]TestCase, error)
	GenerateBatch(ctx context.Context, fns []analysis.FuncInfo) (BatchResult, error)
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

// parseBatchResult extracts batched test cases keyed by function name.
func parseBatchResult(responseText string) (BatchResult, error) {
	if responseText == "" {
		return nil, fmt.Errorf("empty response from LLM")
	}

	jsonStr := extractJSONObject(responseText)
	var result BatchResult
	if err := json.Unmarshal([]byte(jsonStr), &result); err != nil {
		return nil, fmt.Errorf("parsing batch response JSON: %w\nRaw response:\n%s", err, responseText)
	}

	return result, nil
}

// buildPrompt creates the prompt for a single function.
func buildPrompt(fn analysis.FuncInfo) string {
	var b strings.Builder
	b.WriteString(promptPreamble)
	writeFuncSignature(&b, fn)
	b.WriteString(promptResponseSingle)
	return b.String()
}

// buildBatchPrompt creates a prompt for multiple functions in the same package.
func buildBatchPrompt(fns []analysis.FuncInfo) string {
	var b strings.Builder
	b.WriteString(promptPreamble)

	for i, fn := range fns {
		if i > 0 {
			b.WriteString("\n---\n\n")
		}
		fmt.Fprintf(&b, "### Function %d: `%s`\n\n", i+1, fn.QualifiedName())
		writeFuncSignature(&b, fn)
	}

	b.WriteString(promptResponseBatch(fns))
	return b.String()
}

func writeFuncSignature(b *strings.Builder, fn analysis.FuncInfo) {
	b.WriteString("```go\n")
	if fn.Receiver != nil {
		if fn.Receiver.Pointer {
			fmt.Fprintf(b, "func (r *%s) ", fn.Receiver.TypeName)
		} else {
			fmt.Fprintf(b, "func (r %s) ", fn.Receiver.TypeName)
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
			fmt.Fprintf(b, "%s %s", p.Name, p.TypeStr)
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
				fmt.Fprintf(b, "%s %s", r.Name, r.TypeStr)
			} else {
				b.WriteString(r.TypeStr)
			}
		}
		b.WriteString(")")
	}
	b.WriteString("\n```\n\n")

	if fn.Doc != "" {
		b.WriteString(fn.Doc)
		b.WriteString("\n")
	}

	// Parameter details
	hasParams := false
	for _, p := range fn.Params {
		if p.TypeStr == "context.Context" {
			continue
		}
		if !hasParams {
			b.WriteString("Parameters:\n")
			hasParams = true
		}
		fmt.Fprintf(b, "- `%s` (%s, %s)\n", p.Name, p.TypeStr, p.Kind)
	}
	b.WriteString("\n")

	// Include struct type definitions so the AI understands the schema
	if len(fn.TypeDefs) > 0 {
		b.WriteString("Type definitions:\n\n")
		for _, td := range fn.TypeDefs {
			fmt.Fprintf(b, "```go\ntype %s struct {\n", td.Name)
			for _, f := range td.Fields {
				jsonTag := f.JSONTag
				if jsonTag == "" {
					jsonTag = f.Name
				}
				fmt.Fprintf(b, "    %s %s `json:\"%s\"`\n", f.Name, f.TypeStr, jsonTag)
			}
			b.WriteString("}\n```\n\n")
		}
	}
}

const promptPreamble = `You are generating test inputs for Go functions. Your job is to pick INPUTS ONLY.
Do NOT predict or guess function outputs. The test framework records actual outputs separately.

Focus on:
- Boundary conditions (zero values, empty strings, nil, max values, off-by-one)
- Adversarial inputs (malformed data, injection attempts, unicode edge cases)
- Spec edge cases (valid-but-unusual values per the function's implied contract)
- Error-triggering inputs (values likely to cause validation failures or errors)
- Happy path (at least 1-2 normal, realistic inputs)

CRITICAL JSON rules:
- All string values must be literal JSON strings. NO code expressions like "a".repeat(N).
- NO JavaScript, NO Python, NO code of any kind in the JSON values.
- NO trailing commas, NO comments.
- For context.Context params, omit them (test harness injects context.Background()).
- For testing.T params, omit them (injected by test harness).
- For struct types, provide JSON objects matching struct fields.
- For pointer types, provide the value or null for nil.

`

const promptResponseSingle = `Generate 5-10 test cases. Respond with ONLY a JSON array, no explanation.

Example:
` + "```json\n" + `[
  {"name": "empty_input", "inputs": {"s": ""}},
  {"name": "valid_basic", "inputs": {"s": "hello"}},
  {"name": "unicode", "inputs": {"s": "日本語"}}
]
` + "```\n"

func promptResponseBatch(fns []analysis.FuncInfo) string {
	var b strings.Builder
	b.WriteString(`Generate 5-10 test cases PER function. Respond with ONLY a JSON object
keyed by function name (use the exact names below), no explanation.

Expected keys: `)

	for i, fn := range fns {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "`%s`", fn.QualifiedName())
	}

	b.WriteString("\n\nExample:\n")
	b.WriteString("```json\n")
	b.WriteString("{\n")
	b.WriteString(`  "FuncA": [`)
	b.WriteString("\n")
	b.WriteString(`    {"name": "empty", "inputs": {"x": ""}},`)
	b.WriteString("\n")
	b.WriteString(`    {"name": "valid", "inputs": {"x": "hello"}}`)
	b.WriteString("\n")
	b.WriteString("  ],\n")
	b.WriteString(`  "FuncB": [`)
	b.WriteString("\n")
	b.WriteString(`    {"name": "zero", "inputs": {"n": 0}},`)
	b.WriteString("\n")
	b.WriteString(`    {"name": "negative", "inputs": {"n": -1}}`)
	b.WriteString("\n")
	b.WriteString("  ]\n")
	b.WriteString("}\n")
	b.WriteString("```\n")
	return b.String()
}

// extractJSON finds a JSON array in the response.
func extractJSON(s string) string {
	s = stripCodeFences(s)
	start := strings.Index(s, "[")
	end := strings.LastIndex(s, "]")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

// extractJSONObject finds a JSON object in the response.
func extractJSONObject(s string) string {
	s = stripCodeFences(s)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func stripCodeFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		lines := strings.SplitN(s, "\n", 2)
		if len(lines) > 1 {
			s = lines[1]
		}
		if idx := strings.LastIndex(s, "```"); idx >= 0 {
			s = s[:idx]
		}
	}
	return strings.TrimSpace(s)
}
