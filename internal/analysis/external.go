package analysis

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/packages"
)

// ExternalResource describes why a function was flagged.
type ExternalResource struct {
	Func    FuncInfo
	Reason  string // e.g., "calls net/http.Get"
	Package string // e.g., "net/http"
}

// riskyPackages: packages where any call (or specific functions) indicate external I/O.
// nil value = any function in the package is risky.
// map value = only those specific functions are risky.
var riskyPackages = map[string]map[string]bool{
	"net/http": nil, // any usage
	"net":      nil,
	"net/smtp": nil,
	"net/rpc":  nil,
	"os/exec":  nil,
	"database/sql": nil,

	// os: only write/mutate operations
	"os": {
		"WriteFile": true, "Create": true, "Remove": true, "RemoveAll": true,
		"Mkdir": true, "MkdirAll": true, "Rename": true, "Chmod": true,
		"Chown": true, "Truncate": true, "Link": true, "Symlink": true,
		"Setenv": true, "Unsetenv": true,
	},

	// gRPC: only connection/server operations, NOT protobuf message operations
	"google.golang.org/grpc": {
		"Dial": true, "DialContext": true, "NewServer": true,
		"NewClient": true, "NewClientConn": true,
	},
}

// safePackages: packages that look like they might be risky but are actually
// pure local operations — do NOT flag these.
var safePackages = map[string]bool{
	"google.golang.org/protobuf/proto":        true, // Marshal/Unmarshal are local
	"google.golang.org/protobuf/encoding/protojson": true,
	"google.golang.org/protobuf/encoding/prototext": true,
	"github.com/golang/protobuf/proto":        true, // legacy proto package
}

// Common third-party packages that access external resources.
var riskyPrefixes = []string{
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
// Protobuf message types and proto.Marshal/Unmarshal are NOT flagged.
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
			if strings.HasSuffix(filename, ".pb.go") {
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

		// Case 3: Check types for gRPC client connection types
		// Only flag actual connection types, not protobuf message types
		if calledPkg == "" {
			if tv, ok := pkg.TypesInfo.Types[sel.X]; ok {
				typStr := tv.Type.String()
				if isGRPCConnectionType(typStr) {
					calledPkg = "google.golang.org/grpc"
					reason = "calls gRPC method " + sel.Sel.Name + " on " + typStr
				}
			}
		}

		// Skip safe packages
		if safePackages[calledPkg] {
			return true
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

	// Check function parameters for risky connection/client types
	// (e.g., *sql.DB, *grpc.ClientConn — but NOT *pb.MyMessage)
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			if tv, ok := pkg.TypesInfo.Types[field.Type]; ok {
				typStr := tv.Type.String()

				// Skip protobuf message types — these are pure data, not I/O
				if isProtobufMessageType(typStr) {
					continue
				}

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

// matchRiskyType checks if a type string references a risky package.
// Does NOT flag protobuf message types.
func matchRiskyType(typStr string, funcName string) (string, string) {
	// Skip protobuf message types entirely
	if isProtobufMessageType(typStr) {
		return "", ""
	}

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
	return "", ""
}

// isGRPCConnectionType returns true for gRPC connection/client types that
// imply network I/O, but NOT for protobuf message types.
func isGRPCConnectionType(typStr string) bool {
	// Actual gRPC connection types
	if strings.Contains(typStr, "grpc.ClientConn") ||
		strings.Contains(typStr, "grpc.Server") ||
		strings.Contains(typStr, "grpc.ClientStream") ||
		strings.Contains(typStr, "grpc.ServerStream") {
		return true
	}
	// Generated gRPC service clients (end in "Client" and are interfaces wrapping grpc)
	// e.g., pb.OrderServiceClient — these make real RPCs
	if strings.Contains(typStr, "ServiceClient") && !strings.Contains(typStr, "mock") {
		return true
	}
	return false
}

// isProtobufMessageType returns true for protobuf message types that are
// pure data structures — safe to use as test inputs/outputs.
func isProtobufMessageType(typStr string) bool {
	// Protobuf message types implement proto.Message but are just structs.
	// They typically live in packages containing "proto" or "pb" but are NOT
	// in the grpc package itself.

	// Safe: types from protobuf packages (marshaling/unmarshaling is local)
	for pkg := range safePackages {
		if strings.Contains(typStr, pkg) {
			return true
		}
	}

	// Heuristic: types in packages ending with /proto or /pb are usually messages
	// e.g., *myapp/internal/proto.OrderBook, *myapp/api/pb.UserRequest
	if strings.Contains(typStr, "/proto.") || strings.Contains(typStr, "/pb.") ||
		strings.Contains(typStr, "/proto/") || strings.Contains(typStr, "/pb/") {
		// But NOT if it's a gRPC service client/server
		if strings.Contains(typStr, "ServiceClient") || strings.Contains(typStr, "ServiceServer") {
			return false
		}
		return true
	}

	return false
}

// isRisky checks if a package + function combination is considered risky.
func isRisky(calledPkg string, calledFunc string) bool {
	if safePackages[calledPkg] {
		return false
	}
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
