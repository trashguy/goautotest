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
	seen := make(map[string]bool) // dedupe by package

	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		// Check selector expressions: pkg.Func()
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}

		// Resolve the package of the called function via type info
		if pkg.TypesInfo == nil {
			return true
		}

		var calledPkg string
		var calledFunc string

		// Try to resolve via Uses
		if ident, ok := sel.X.(*ast.Ident); ok {
			if obj, exists := pkg.TypesInfo.Uses[ident]; exists {
				if pkgName, ok := obj.(*types.PkgName); ok {
					calledPkg = pkgName.Imported().Path()
					calledFunc = sel.Sel.Name
				}
			}
		}

		// Also check method calls on typed objects
		if calledPkg == "" {
			if selObj := pkg.TypesInfo.Uses[sel.Sel]; selObj != nil {
				if fn, ok := selObj.(*types.Func); ok {
					if recv := fn.Type().(*types.Signature).Recv(); recv != nil {
						typStr := recv.Type().String()
						// Extract package path from type
						for prefix := range riskyPackages {
							if strings.Contains(typStr, prefix) {
								calledPkg = prefix
								calledFunc = sel.Sel.Name
								break
							}
						}
						for _, prefix := range riskyPrefixes {
							if strings.Contains(typStr, prefix) {
								calledPkg = prefix
								calledFunc = sel.Sel.Name
								break
							}
						}
					}
				}
			}
		}

		if calledPkg == "" {
			return true
		}

		// Check against risky packages
		if funcs, exists := riskyPackages[calledPkg]; exists {
			if seen[calledPkg] {
				return true
			}
			if funcs == nil || funcs[calledFunc] {
				seen[calledPkg] = true
				results = append(results, callInfo{
					pkg:    calledPkg,
					reason: "calls " + calledPkg + "." + calledFunc,
				})
			}
			return true
		}

		// Check against risky prefixes (third-party)
		for _, prefix := range riskyPrefixes {
			if strings.HasPrefix(calledPkg, prefix) {
				if seen[calledPkg] {
					return true
				}
				seen[calledPkg] = true
				results = append(results, callInfo{
					pkg:    calledPkg,
					reason: "calls " + calledPkg + "." + calledFunc,
				})
				return true
			}
		}

		return true
	})

	return results
}
