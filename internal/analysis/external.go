package analysis

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/packages"
)

// ExternalResource describes why a function was flagged.
type ExternalResource struct {
	Func   FuncInfo
	Reason string // e.g., "calls net/http.Get"
	Package string // e.g., "net/http"
}

// risky packages and which functions within them are considered external-resource access.
// Empty function list = any usage of the package is flagged.
var riskyPackages = map[string]map[string]bool{
	"net/http":    nil, // any usage
	"net":         nil,
	"net/smtp":    nil,
	"net/rpc":     nil,
	"os/exec":     nil,
	"database/sql": nil,

	// os: only flag write/mutate operations, not reads
	"os": {
		"WriteFile": true, "Create": true, "Remove": true, "RemoveAll": true,
		"Mkdir": true, "MkdirAll": true, "Rename": true, "Chmod": true,
		"Chown": true, "Truncate": true, "Link": true, "Symlink": true,
		"Setenv": true, "Unsetenv": true,
	},
}

// Common third-party packages that access external resources.
var riskyPrefixes = []string{
	"google.golang.org/grpc",
	"google.golang.org/api",
	"github.com/aws/aws-sdk",
	"github.com/Azure/azure-sdk",
	"cloud.google.com/go",
	"go.mongodb.org/mongo-driver",
	"github.com/go-redis/redis",
	"github.com/redis/go-redis",
	"github.com/jackc/pgx",
	"github.com/lib/pq",
	"github.com/go-sql-driver/mysql",
	"github.com/nats-io/nats.go",
	"github.com/rabbitmq/amqp091-go",
	"github.com/segmentio/kafka-go",
	"github.com/elastic/go-elasticsearch",
}

// DetectExternalResources scans exported functions for calls to packages
// that access network, filesystem, databases, or external processes.
func DetectExternalResources(patterns []string) ([]ExternalResource, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
			packages.NeedTypes | packages.NeedTypesInfo,
	}

	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, err
	}

	var results []ExternalResource

	for _, pkg := range pkgs {
		if pkg.Types == nil {
			continue
		}

		for i, file := range pkg.Syntax {
			filename := pkg.GoFiles[i]
			if strings.HasSuffix(filename, "_test.go") {
				continue
			}
			// Skip protobuf generated files
			if strings.HasSuffix(filename, ".pb.go") || strings.HasSuffix(filename, "_grpc.pb.go") {
				continue
			}

			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !fn.Name.IsExported() || fn.Body == nil {
					continue
				}

				reasons := scanFuncBody(pkg, fn)
				if len(reasons) > 0 {
					fi := extractFunc(pkg, fn, filename)
					for _, r := range reasons {
						results = append(results, ExternalResource{
							Func:    fi,
							Reason:  r.reason,
							Package: r.pkg,
						})
					}
				}
			}
		}
	}

	return results, nil
}

type callInfo struct {
	pkg    string
	reason string
}

func scanFuncBody(pkg *packages.Package, fn *ast.FuncDecl) []callInfo {
	var results []callInfo
	seen := make(map[string]bool)

	ast.Inspect(fn.Body, func(n ast.Node) bool {
		// Check all selector expressions (both calls and field access)
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}

		if pkg.TypesInfo == nil {
			return true
		}

		var calledPkg string
		var calledFunc string
		var reason string

		// Case 1: Direct package call — pkg.Func()
		if ident, ok := sel.X.(*ast.Ident); ok {
			if obj, exists := pkg.TypesInfo.Uses[ident]; exists {
				if pkgName, ok := obj.(*types.PkgName); ok {
					calledPkg = pkgName.Imported().Path()
					calledFunc = sel.Sel.Name
					reason = "calls " + calledPkg + "." + calledFunc
				}
			}
		}

		// Case 2: Method call on a typed receiver — obj.Method()
		if calledPkg == "" {
			if selObj := pkg.TypesInfo.Uses[sel.Sel]; selObj != nil {
				if fn, ok := selObj.(*types.Func); ok {
					sig, ok := fn.Type().(*types.Signature)
					if ok && sig.Recv() != nil {
						typStr := sig.Recv().Type().String()
						calledPkg, reason = matchRiskyType(typStr, sel.Sel.Name)
					}
				}
			}
		}

		// Case 3: Check types of all expressions for gRPC client interfaces
		// e.g., using a pb.SomeServiceClient which wraps grpc.ClientConnInterface
		if calledPkg == "" {
			if tv, ok := pkg.TypesInfo.Types[sel.X]; ok {
				typStr := tv.Type.String()
				calledPkg, reason = matchRiskyType(typStr, sel.Sel.Name)
			}
		}

		if calledPkg == "" || seen[calledPkg] {
			return true
		}

		if isRisky(calledPkg, calledFunc) {
			seen[calledPkg] = true
			results = append(results, callInfo{pkg: calledPkg, reason: reason})
		}

		return true
	})

	// Also check function parameters for risky types (e.g., grpc.ClientConnInterface, *sql.DB)
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			if tv, ok := pkg.TypesInfo.Types[field.Type]; ok {
				typStr := tv.Type.String()
				pkg, reason := matchRiskyType(typStr, "")
				if pkg != "" && !seen[pkg] {
					seen[pkg] = true
					if reason == "" {
						reason = "accepts " + typStr
					}
					results = append(results, callInfo{pkg: pkg, reason: reason})
				}
			}
		}
	}

	return results
}

// matchRiskyType checks if a type string contains a risky package reference.
// Catches things like *google.golang.org/grpc.ClientConn, pb.ServiceClient, etc.
func matchRiskyType(typStr string, funcName string) (string, string) {
	for pkg := range riskyPackages {
		if strings.Contains(typStr, pkg) {
			reason := "uses type from " + pkg
			if funcName != "" {
				reason = "calls " + pkg + "." + funcName
			}
			return pkg, reason
		}
	}
	for _, prefix := range riskyPrefixes {
		if strings.Contains(typStr, prefix) {
			reason := "uses type from " + prefix
			if funcName != "" {
				reason = "calls " + prefix + "." + funcName
			}
			return prefix, reason
		}
	}
	// Detect gRPC generated client types (usually end in "Client" and contain grpc)
	if strings.Contains(typStr, "grpc") || strings.Contains(typStr, "ClientConn") {
		reason := "uses gRPC type " + typStr
		if funcName != "" {
			reason = "calls gRPC method " + funcName + " on " + typStr
		}
		return "google.golang.org/grpc", reason
	}
	return "", ""
}

// isRisky checks if a package + function combination is considered risky.
func isRisky(calledPkg string, calledFunc string) bool {
	if funcs, exists := riskyPackages[calledPkg]; exists {
		return funcs == nil || funcs[calledFunc]
	}
	for _, prefix := range riskyPrefixes {
		if strings.HasPrefix(calledPkg, prefix) {
			return true
		}
	}
	return false
}
