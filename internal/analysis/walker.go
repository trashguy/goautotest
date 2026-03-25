package analysis

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/packages"
)

// FuncInfo describes an exported function or method extracted via AST + go/types.
type FuncInfo struct {
	Package     string       // package name
	PackagePath string       // full import path
	PackageDir  string       // directory on disk
	Name        string       // function name
	Receiver    *ReceiverInfo
	Params      []ParamInfo
	Results     []ResultInfo
	TypeDefs    []TypeDef    // struct definitions for param/result types
	Doc         string // godoc comment
	Filename    string
	Line        int
	SignatureHash string
}

// TypeDef describes a struct type used in function params or results.
type TypeDef struct {
	Name   string     // type name, e.g. "UserRequest"
	Fields []FieldDef // struct fields
}

// FieldDef describes a single struct field.
type FieldDef struct {
	Name    string // field name
	TypeStr string // type as string
	JSONTag string // json tag value, if any
}

// ReceiverInfo describes a method receiver.
type ReceiverInfo struct {
	Name     string
	TypeName string
	Pointer  bool
}

// ParamInfo describes a function parameter with resolved type information.
type ParamInfo struct {
	Name    string
	TypeStr string // fully qualified type string, e.g. "context.Context", "*UserRequest"
	// Underlying kind for the generator to reason about
	Kind string // "basic", "struct", "slice", "map", "interface", "pointer", "func", "chan", "array"
}

// ResultInfo describes a return value.
type ResultInfo struct {
	Name    string
	TypeStr string
	IsError bool
}

// PackageInfo groups functions from a single package.
type PackageInfo struct {
	Name      string
	Path      string
	Dir       string
	Functions []FuncInfo
}

// QualifiedName returns "TypeName.FuncName" for methods or "FuncName" for functions.
func (f FuncInfo) QualifiedName() string {
	if f.Receiver != nil {
		return f.Receiver.TypeName + "." + f.Name
	}
	return f.Name
}

// TestFuncName returns the Go test function name, e.g. "TestAutotest_ParseEmail"
// or "TestAutotest_UserService_CreateUser".
func (f FuncInfo) TestFuncName() string {
	if f.Receiver != nil {
		return "TestAutotest_" + f.Receiver.TypeName + "_" + f.Name
	}
	return "TestAutotest_" + f.Name
}

// SignatureString returns a canonical string representation of the function signature
// used for hashing and staleness detection.
func (f FuncInfo) SignatureString() string {
	var b strings.Builder
	if f.Receiver != nil {
		if f.Receiver.Pointer {
			b.WriteString("(*")
			b.WriteString(f.Receiver.TypeName)
			b.WriteString(").")
		} else {
			b.WriteString("(")
			b.WriteString(f.Receiver.TypeName)
			b.WriteString(").")
		}
	}
	b.WriteString(f.Name)
	b.WriteString("(")
	for i, p := range f.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(p.TypeStr)
	}
	b.WriteString(") (")
	for i, r := range f.Results {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(r.TypeStr)
	}
	b.WriteString(")")
	return b.String()
}

func computeSignatureHash(sig string) string {
	h := sha256.Sum256([]byte(sig))
	return fmt.Sprintf("%x", h[:8])
}

// WalkPackages loads the specified Go packages and extracts all exported
// function/method signatures using go/ast and go/types.
func WalkPackages(patterns []string) ([]PackageInfo, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
			packages.NeedTypes | packages.NeedTypesInfo,
	}

	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, fmt.Errorf("loading packages: %w", err)
	}

	// Load ignore patterns from .goautotestignore
	ignorePatterns := loadIgnorePatterns()

	var result []PackageInfo
	for _, pkg := range pkgs {
		// Report load errors but don't skip entirely
		for _, e := range pkg.Errors {
			fmt.Printf("  warning: %s: %v\n", pkg.PkgPath, e)
		}
		if pkg.Types == nil {
			continue
		}

		pi := PackageInfo{
			Name: pkg.Name,
			Path: pkg.PkgPath,
		}
		if len(pkg.GoFiles) > 0 {
			pi.Dir = filepath.Dir(pkg.GoFiles[0])
		}

		for i, file := range pkg.Syntax {
			filename := pkg.GoFiles[i]
			// Skip test files and generated protobuf files
			if strings.HasSuffix(filename, "_test.go") {
				continue
			}
			if strings.HasSuffix(filename, ".pb.go") {
				continue
			}

			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !fn.Name.IsExported() {
					continue
				}

				// Check for //goautotest:skip directive
				if hasSkipDirective(fn) {
					continue
				}

				fi := extractFunc(pkg, fn, filename)

				// Check against ignore patterns
				if isIgnored(fi, ignorePatterns) {
					continue
				}

				pi.Functions = append(pi.Functions, fi)
			}
		}

		if len(pi.Functions) > 0 {
			result = append(result, pi)
		}
	}

	return result, nil
}

// hasSkipDirective checks if a function has a //goautotest:skip comment.
func hasSkipDirective(fn *ast.FuncDecl) bool {
	if fn.Doc == nil {
		return false
	}
	for _, comment := range fn.Doc.List {
		if strings.Contains(comment.Text, "goautotest:skip") {
			return true
		}
	}
	return false
}

// loadIgnorePatterns reads .goautotestignore from the working directory
// and any parent directories (like .gitignore). Each line is a glob pattern.
// Lines starting with # are comments. Empty lines are ignored.
//
// Pattern format:
//
//	FuncName           — matches function by name
//	pkg/path/*         — matches all functions in a package
//	*Token*            — matches any function containing "Token"
//	auth/*             — matches all functions in packages ending with "auth"
//	auth/Poll*         — matches functions starting with "Poll" in auth packages
func loadIgnorePatterns() []string {
	var patterns []string

	// Walk up from cwd looking for .goautotestignore files
	dir, err := os.Getwd()
	if err != nil {
		return nil
	}

	for {
		path := filepath.Join(dir, ".goautotestignore")
		if p := readIgnoreFile(path); len(p) > 0 {
			patterns = append(patterns, p...)
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	return patterns
}

func readIgnoreFile(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var patterns []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns = append(patterns, line)
	}
	return patterns
}

// isIgnored checks if a function matches any ignore pattern.
// Patterns can match against:
//   - Just the function name: "FuncName" or "*Token*"
//   - Package-qualified: "auth/*" or "auth/Poll*"
//   - Full path: "internal/auth/Poll*"
func isIgnored(fn FuncInfo, patterns []string) bool {
	qualName := fn.QualifiedName() // "TypeName.FuncName" or "FuncName"

	for _, pattern := range patterns {
		// Try matching against just the function/method name
		if matched, _ := filepath.Match(pattern, qualName); matched {
			return true
		}
		if matched, _ := filepath.Match(pattern, fn.Name); matched {
			return true
		}

		// Try matching against pkgname/funcname
		if strings.Contains(pattern, "/") {
			pkgFunc := fn.Package + "/" + qualName
			if matched, _ := filepath.Match(pattern, pkgFunc); matched {
				return true
			}
			// Also try with full package path segments
			// e.g., "internal/auth/Poll*" matches against "internal/auth/PollForToken"
			fullPath := fn.PackagePath + "/" + qualName
			if matched, _ := filepath.Match(pattern, fullPath); matched {
				return true
			}
		}
	}
	return false
}

func extractFunc(pkg *packages.Package, fn *ast.FuncDecl, filename string) FuncInfo {
	fi := FuncInfo{
		Package:     pkg.Name,
		PackagePath: pkg.PkgPath,
		PackageDir:  filepath.Dir(filename),
		Name:        fn.Name.Name,
		Filename:    filename,
		Line:        pkg.Fset.Position(fn.Pos()).Line,
	}

	// Doc comment
	if fn.Doc != nil {
		fi.Doc = fn.Doc.Text()
	}

	// Receiver
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		recv := fn.Recv.List[0]
		ri := &ReceiverInfo{}
		if len(recv.Names) > 0 {
			ri.Name = recv.Names[0].Name
		}
		ri.TypeName, ri.Pointer = extractReceiverType(recv.Type)
		fi.Receiver = ri
	}

	// Parameters
	if fn.Type.Params != nil {
		fi.Params = extractFields(pkg, fn.Type.Params)
	}

	// Results
	if fn.Type.Results != nil {
		for _, field := range fn.Type.Results.List {
			typeStr := resolveTypeString(pkg, field.Type)
			ri := ResultInfo{
				TypeStr: typeStr,
				IsError: typeStr == "error",
			}
			if len(field.Names) > 0 {
				ri.Name = field.Names[0].Name
			}
			// If field has multiple names, duplicate
			if len(field.Names) <= 1 {
				fi.Results = append(fi.Results, ri)
			} else {
				for _, name := range field.Names {
					r := ri
					r.Name = name.Name
					fi.Results = append(fi.Results, r)
				}
			}
		}
	}

	// Resolve struct type definitions for params and results
	fi.TypeDefs = resolveTypeDefs(pkg, fn)

	sig := fi.SignatureString()
	fi.SignatureHash = computeSignatureHash(sig)

	return fi
}

// resolveTypeDefs extracts struct field definitions for all named types
// used in the function's parameters and return values.
func resolveTypeDefs(pkg *packages.Package, fn *ast.FuncDecl) []TypeDef {
	if pkg.TypesInfo == nil {
		return nil
	}

	seen := make(map[string]bool)
	var defs []TypeDef

	// Collect type expressions from params and results
	var exprs []ast.Expr
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			exprs = append(exprs, field.Type)
		}
	}
	if fn.Type.Results != nil {
		for _, field := range fn.Type.Results.List {
			exprs = append(exprs, field.Type)
		}
	}

	for _, expr := range exprs {
		tv, ok := pkg.TypesInfo.Types[expr]
		if !ok {
			continue
		}

		// Unwrap pointer/slice to get the underlying type
		typ := tv.Type
		for {
			switch t := typ.(type) {
			case *types.Pointer:
				typ = t.Elem()
				continue
			case *types.Slice:
				typ = t.Elem()
				continue
			}
			break
		}

		// Check if it's a named struct type
		named, ok := typ.(*types.Named)
		if !ok {
			continue
		}

		structType, ok := named.Underlying().(*types.Struct)
		if !ok {
			continue
		}

		typeName := named.Obj().Name()
		if seen[typeName] {
			continue
		}
		seen[typeName] = true

		td := TypeDef{Name: typeName}
		for i := 0; i < structType.NumFields(); i++ {
			field := structType.Field(i)
			if !field.Exported() {
				continue
			}
			fd := FieldDef{
				Name:    field.Name(),
				TypeStr: field.Type().String(),
			}
			// Extract json tag
			tag := structType.Tag(i)
			if jsonTag := extractJSONTag(tag); jsonTag != "" {
				fd.JSONTag = jsonTag
			}
			td.Fields = append(td.Fields, fd)
		}

		if len(td.Fields) > 0 {
			defs = append(defs, td)
		}
	}

	return defs
}

func extractJSONTag(tag string) string {
	// Parse `json:"name,omitempty"` from struct tag
	for _, part := range strings.Split(tag, " ") {
		part = strings.Trim(part, "`")
		if strings.HasPrefix(part, `json:"`) {
			val := strings.TrimPrefix(part, `json:"`)
			val = strings.TrimSuffix(val, `"`)
			// Take just the name part (before comma)
			if idx := strings.Index(val, ","); idx >= 0 {
				return val[:idx]
			}
			return val
		}
	}
	return ""
}

func extractFields(pkg *packages.Package, fields *ast.FieldList) []ParamInfo {
	var params []ParamInfo
	for _, field := range fields.List {
		typeStr := resolveTypeString(pkg, field.Type)
		kind := classifyType(field.Type)
		if len(field.Names) == 0 {
			// Unnamed parameter
			params = append(params, ParamInfo{TypeStr: typeStr, Kind: kind})
		} else {
			for _, name := range field.Names {
				params = append(params, ParamInfo{
					Name:    name.Name,
					TypeStr: typeStr,
					Kind:    kind,
				})
			}
		}
	}
	return params
}

func resolveTypeString(pkg *packages.Package, expr ast.Expr) string {
	// Use go/types for accurate type resolution
	if pkg.TypesInfo != nil {
		if tv, ok := pkg.TypesInfo.Types[expr]; ok {
			return tv.Type.String()
		}
	}
	// Fallback: use token-based approach
	return exprToString(pkg.Fset, expr)
}

func exprToString(fset *token.FileSet, expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprToString(fset, e.X) + "." + e.Sel.Name
	case *ast.StarExpr:
		return "*" + exprToString(fset, e.X)
	case *ast.ArrayType:
		if e.Len == nil {
			return "[]" + exprToString(fset, e.Elt)
		}
		return "[...]" + exprToString(fset, e.Elt)
	case *ast.MapType:
		return "map[" + exprToString(fset, e.Key) + "]" + exprToString(fset, e.Value)
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.Ellipsis:
		return "..." + exprToString(fset, e.Elt)
	default:
		return fmt.Sprintf("%T", expr)
	}
}

func extractReceiverType(expr ast.Expr) (typeName string, pointer bool) {
	switch e := expr.(type) {
	case *ast.StarExpr:
		name, _ := extractReceiverType(e.X)
		return name, true
	case *ast.Ident:
		return e.Name, false
	case *ast.IndexExpr:
		// Generic type T[P]
		name, _ := extractReceiverType(e.X)
		return name, false
	case *ast.IndexListExpr:
		// Generic type T[P1, P2]
		name, _ := extractReceiverType(e.X)
		return name, false
	default:
		return fmt.Sprintf("%T", expr), false
	}
}

func classifyType(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		switch e.Name {
		case "bool", "string", "int", "int8", "int16", "int32", "int64",
			"uint", "uint8", "uint16", "uint32", "uint64",
			"float32", "float64", "complex64", "complex128",
			"byte", "rune", "uintptr", "error":
			return "basic"
		}
		return "named"
	case *ast.StarExpr:
		return "pointer"
	case *ast.ArrayType:
		if e.Len == nil {
			return "slice"
		}
		return "array"
	case *ast.MapType:
		return "map"
	case *ast.InterfaceType:
		return "interface"
	case *ast.FuncType:
		return "func"
	case *ast.ChanType:
		return "chan"
	case *ast.SelectorExpr:
		return "named"
	case *ast.Ellipsis:
		return "slice" // variadic
	default:
		return "unknown"
	}
}
