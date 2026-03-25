// Package renderer generates _test.go files from function info and test cases.
package renderer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/trashguy/goautotest/internal/analysis"
	"github.com/trashguy/goautotest/internal/generator"
)

// Renderer produces _test.go files from function signatures and test cases.
type Renderer struct {
	tmpl *template.Template
}

// New creates a Renderer with the embedded test template.
func New() *Renderer {
	funcMap := template.FuncMap{
		"jsonMarshal": func(v any) string {
			b, _ := json.Marshal(v)
			return string(b)
		},
		"hasContext": func(params []analysis.ParamInfo) bool {
			for _, p := range params {
				if p.TypeStr == "context.Context" {
					return true
				}
			}
			return false
		},
		"nonContextParams": func(params []analysis.ParamInfo) []analysis.ParamInfo {
			var out []analysis.ParamInfo
			for _, p := range params {
				if p.TypeStr != "context.Context" {
					out = append(out, p)
				}
			}
			return out
		},
		"testableParams": func(params []analysis.ParamInfo) []analysis.ParamInfo {
			var out []analysis.ParamInfo
			for _, p := range params {
				if p.TypeStr == "context.Context" {
					continue
				}
				if p.TypeStr == "*testing.T" || p.TypeStr == "testing.T" {
					continue
				}
				if p.Kind == "func" || p.Kind == "chan" || p.Kind == "interface" {
					continue
				}
				out = append(out, p)
			}
			return out
		},
		"isSkippedParam": func(p analysis.ParamInfo) bool {
			return p.TypeStr == "context.Context" || p.Kind == "func" || p.Kind == "chan" || p.Kind == "interface"
		},
		"callArgs": func(fn analysis.FuncInfo) string {
			var args []string
			for _, p := range fn.Params {
				if p.TypeStr == "context.Context" {
					args = append(args, "context.Background()")
				} else if p.TypeStr == "*testing.T" || p.TypeStr == "testing.T" {
					args = append(args, "t")
				} else if p.Kind == "func" || p.Kind == "chan" || p.Kind == "interface" {
					args = append(args, "nil")
				} else {
					args = append(args, "input."+exportedName(p.Name))
				}
			}
			return strings.Join(args, ", ")
		},
		"resultVars": func(fn analysis.FuncInfo) string {
			if len(fn.Results) == 0 {
				return ""
			}
			vars := make([]string, len(fn.Results))
			for i, r := range fn.Results {
				if r.IsError {
					vars[i] = "err"
				} else if i == 0 {
					vars[i] = "got"
				} else {
					vars[i] = fmt.Sprintf("got%d", i)
				}
			}
			return strings.Join(vars, ", ") + " := "
		},
		"snapshotArgs": func(fn analysis.FuncInfo) string {
			var args []string
			for i, r := range fn.Results {
				if r.IsError {
					args = append(args, "err")
				} else if i == 0 {
					args = append(args, "got")
				} else {
					args = append(args, fmt.Sprintf("got%d", i))
				}
			}
			return strings.Join(args, ", ")
		},
		"exportedName": exportedName,
		"structField": func(pkgPath string, p analysis.ParamInfo) string {
			return fmt.Sprintf("%s %s", exportedName(p.Name), localType(p.TypeStr, pkgPath))
		},
		"localType": func(typeStr string, pkgPath string) string {
			return localType(typeStr, pkgPath)
		},
		"lower":     strings.ToLower,
	}

	tmpl := template.Must(template.New("test").Funcs(funcMap).Parse(testTemplate))
	return &Renderer{tmpl: tmpl}
}

// RenderTestFile generates and writes a _test.go file for the given function.
func (r *Renderer) RenderTestFile(pkg analysis.PackageInfo, fn analysis.FuncInfo, cases []generator.TestCase) error {
	isSelfTest := fn.PackagePath == "github.com/trashguy/goautotest/internal/snapshot"
	data := templateData{
		Package:    pkg.Name,
		Func:       fn,
		Cases:      cases,
		Imports:    computeImports(fn),
		IsSelfTest: isSelfTest,
	}

	var buf bytes.Buffer
	if err := r.tmpl.Execute(&buf, data); err != nil {
		return fmt.Errorf("executing template: %w", err)
	}

	// Format the generated code
	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		// Write unformatted for debugging
		formatted = buf.Bytes()
		fmt.Printf("  Warning: generated code has formatting issues: %v\n", err)
	}

	outFile := filepath.Join(pkg.Dir, fmt.Sprintf("%s_autotest_test.go",
		strings.ToLower(fn.QualifiedName())))

	if err := os.WriteFile(outFile, formatted, 0o644); err != nil {
		return fmt.Errorf("writing test file: %w", err)
	}

	fmt.Printf("  Wrote %s\n", outFile)
	return nil
}

type templateData struct {
	Package    string
	Func       analysis.FuncInfo
	Cases      []generator.TestCase
	Imports    []string
	IsSelfTest bool // true when testing goautotest's own snapshot package
}

func computeImports(fn analysis.FuncInfo) []string {
	imports := map[string]bool{
		"testing": true,
	}

	// Only add snapshot/fmt if we'll actually emit the snapshot call (not receivers, not self-test)
	isReceiver := fn.Receiver != nil
	isSelfTest := fn.PackagePath == "github.com/trashguy/goautotest/internal/snapshot"
	if !isReceiver && !isSelfTest {
		imports["github.com/trashguy/goautotest/internal/snapshot"] = true
		imports["fmt"] = true // used by panic recovery
	}

	// For receiver methods, the body is just t.Skip — but we still need imports
	// for the input struct fields if there are testable params
	if isReceiver {
		receiverImports := map[string]bool{"testing": true}
		hasParams := false
		for _, p := range fn.Params {
			if p.TypeStr == "context.Context" || p.TypeStr == "*testing.T" || p.TypeStr == "testing.T" {
				continue
			}
			if p.Kind == "func" || p.Kind == "chan" || p.Kind == "interface" {
				continue
			}
			hasParams = true
			if pkg := extractImportPath(p.TypeStr); pkg != "" && pkg != fn.PackagePath {
				receiverImports[pkg] = true
			}
		}
		if hasParams {
			receiverImports["encoding/json"] = true
		}
		var result []string
		for imp := range receiverImports {
			result = append(result, imp)
		}
		return result
	}

	// Check if we have testable params (need json + input struct)
	hasTestableParams := false
	for _, p := range fn.Params {
		if p.TypeStr == "context.Context" {
			imports["context"] = true
			continue
		}
		if p.Kind == "func" || p.Kind == "chan" || p.Kind == "interface" {
			continue
		}
		if p.TypeStr == "*testing.T" || p.TypeStr == "testing.T" {
			continue
		}
		hasTestableParams = true
	}

	if hasTestableParams {
		imports["encoding/json"] = true
	}

	// Check if any param types are from other packages
	for _, p := range fn.Params {
		if pkg := extractImportPath(p.TypeStr); pkg != "" && pkg != fn.PackagePath {
			imports[pkg] = true
		}
	}

	var result []string
	for imp := range imports {
		result = append(result, imp)
	}
	return result
}

// extractImportPath pulls the import path from a fully qualified type like
// "github.com/trashguy/goautotest/internal/analysis.FuncInfo" → "github.com/trashguy/goautotest/internal/analysis"
func extractImportPath(typeStr string) string {
	// Strip pointer/slice prefixes
	s := typeStr
	for strings.HasPrefix(s, "*") || strings.HasPrefix(s, "[]") {
		if strings.HasPrefix(s, "*") {
			s = s[1:]
		} else {
			s = s[2:]
		}
	}
	if !strings.Contains(s, "/") {
		return ""
	}
	if idx := strings.LastIndex(s, "."); idx >= 0 {
		return s[:idx]
	}
	return ""
}

func exportedName(name string) string {
	if name == "" {
		return "V"
	}
	// Capitalize first letter
	return strings.ToUpper(name[:1]) + name[1:]
}

// localType converts a fully qualified type to its shortest usable form in the given package.
// For same-package types: "github.com/trashguy/goautotest/internal/analysis.FuncInfo" → "FuncInfo" (when in analysis pkg)
// For cross-package types: "github.com/trashguy/goautotest/internal/analysis.FuncInfo" → "analysis.FuncInfo" (when in generator pkg)
// Keeps stdlib types like "context.Context" as-is.
func localType(typeStr string, currentPkgPath string) string {
	// Handle pointer/slice prefixes
	prefix := ""
	s := typeStr
	for strings.HasPrefix(s, "*") || strings.HasPrefix(s, "[]") {
		if strings.HasPrefix(s, "*") {
			prefix += "*"
			s = s[1:]
		} else {
			prefix += "[]"
			s = s[2:]
		}
	}

	// If it contains a slash, it's a fully qualified type (not stdlib)
	if strings.Contains(s, "/") {
		if idx := strings.LastIndex(s, "."); idx >= 0 {
			pkgPath := s[:idx]
			typeName := s[idx+1:]
			if pkgPath == currentPkgPath {
				// Same package — just the type name
				return prefix + typeName
			}
			// Different package — keep pkg.TypeName
			// Extract short package name from path
			shortPkg := pkgPath
			if slashIdx := strings.LastIndex(pkgPath, "/"); slashIdx >= 0 {
				shortPkg = pkgPath[slashIdx+1:]
			}
			return prefix + shortPkg + "." + typeName
		}
	}

	return typeStr
}

var testTemplate = `// Code generated by goautotest. DO NOT EDIT.
// goautotest:signature {{.Func.SignatureHash}}

package {{.Package}}

import (
{{- range .Imports}}
	"{{.}}"
{{- end}}
)

{{- $fn := .Func}}
{{- $pkgPath := $fn.PackagePath}}
{{- $params := testableParams $fn.Params}}
{{- $selfTest := .IsSelfTest}}

{{if gt (len $params) 0}}
type {{$fn.TestFuncName}}_input struct {
{{- range $params}}
	{{structField $pkgPath .}} ` + "`" + `json:"{{.Name}}"` + "`" + `
{{- end}}
}
{{end}}

func {{$fn.TestFuncName}}(t *testing.T) {
	cases := []struct {
		name      string
		inputJSON string
		skip      string
	}{
{{- range .Cases}}
		{
			name: {{printf "%q" .Name}},
			inputJSON: ` + "`" + `{{jsonMarshal .Inputs}}` + "`" + `,
			{{- if .Skip}}
			skip: {{printf "%q" .Skip}},
			{{- end}}
		},
{{- end}}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip != "" {
				t.Skip(tc.skip)
			}

{{if gt (len $params) 0}}
			var input {{$fn.TestFuncName}}_input
			if err := json.Unmarshal([]byte(tc.inputJSON), &input); err != nil {
				t.Fatalf("failed to unmarshal inputs: %v\nJSON: %s", err, tc.inputJSON)
			}
{{end}}

{{if $fn.Receiver}}
			// TODO: initialize receiver
			// var receiver {{if $fn.Receiver.Pointer}}*{{end}}{{$fn.Receiver.TypeName}}
			t.Skip("receiver initialization required — implement and remove this skip")
{{else if $selfTest}}
			{{resultVars $fn}}{{$fn.Name}}({{callArgs $fn}})
{{- if snapshotArgs $fn}}
			_ = {{snapshotArgs $fn}}
{{- end}}
{{else}}
			defer func() {
				if r := recover(); r != nil {
					snapshot.Match(t, "{{$fn.PackagePath}}", snapshot.Result{
						Error: fmt.Sprintf("panic: %v", r),
					})
				}
			}()

			{{resultVars $fn}}{{$fn.Name}}({{callArgs $fn}})
			snapshot.Match(t, "{{$fn.PackagePath}}", snapshot.NewResult({{snapshotArgs $fn}}))
{{end}}
		})
	}
}
`
