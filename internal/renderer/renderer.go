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

	"goautotest/internal/analysis"
	"goautotest/internal/generator"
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
		"structField": func(p analysis.ParamInfo) string {
			return fmt.Sprintf("%s %s", exportedName(p.Name), localType(p.TypeStr))
		},
		"localType": localType,
		"lower":     strings.ToLower,
	}

	tmpl := template.Must(template.New("test").Funcs(funcMap).Parse(testTemplate))
	return &Renderer{tmpl: tmpl}
}

// RenderTestFile generates and writes a _test.go file for the given function.
func (r *Renderer) RenderTestFile(pkg analysis.PackageInfo, fn analysis.FuncInfo, cases []generator.TestCase) error {
	data := templateData{
		Package:  pkg.Name,
		Func:     fn,
		Cases:    cases,
		Imports:  computeImports(fn),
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
	Package string
	Func    analysis.FuncInfo
	Cases   []generator.TestCase
	Imports []string
}

func computeImports(fn analysis.FuncInfo) []string {
	imports := map[string]bool{
		"testing":  true,
		"fmt":      true,
		"encoding/json": true,
		"goautotest/internal/snapshot": true,
	}

	for _, p := range fn.Params {
		if p.TypeStr == "context.Context" {
			imports["context"] = true
		}
	}

	var result []string
	for imp := range imports {
		result = append(result, imp)
	}
	return result
}

func exportedName(name string) string {
	if name == "" {
		return "V"
	}
	// Capitalize first letter
	return strings.ToUpper(name[:1]) + name[1:]
}

// localType strips the full module path from types that belong to the same package.
// e.g., "*goautotest/testdata/examplepkg.Email" → "*Email"
//       "goautotest/testdata/examplepkg.UserRequest" → "UserRequest"
// Keeps stdlib types like "context.Context" as-is.
func localType(typeStr string) string {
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
	// Strip everything up to and including the last dot
	if strings.Contains(s, "/") {
		if idx := strings.LastIndex(s, "."); idx >= 0 {
			return prefix + s[idx+1:]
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
{{- $params := testableParams $fn.Params}}

{{if gt (len $params) 0}}
type {{$fn.TestFuncName}}_input struct {
{{- range $params}}
	{{structField .}} ` + "`" + `json:"{{.Name}}"` + "`" + `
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
{{else}}
			defer func() {
				if r := recover(); r != nil {
					snapshot.Match(t, snapshot.SnapshotDir(), snapshot.Result{
						Error: fmt.Sprintf("panic: %v", r),
					})
				}
			}()

			{{resultVars $fn}}{{$fn.Name}}({{callArgs $fn}})
			snapshot.Match(t, snapshot.SnapshotDir(), snapshot.NewResult({{snapshotArgs $fn}}))
{{end}}
		})
	}
}
`
