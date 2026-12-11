package tixshared_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/zakotixera/tix-shared"

// Explicit 5-layer architectural assignment for every package in tix-shared.
// Adding a new package requires registering its layer here so upward dependency
// violations are caught automatically during `just arch` / `go test`.
var packageLayers = map[string]int{
	"": 4, // Module root doc/architecture check package

	// Layer 0: Core Primitives (zero internal imports allowed)
	"version": 0,
	"errx":    0,
	"id":      0,
	"clock":   0,
	"money":   0,
	"secret":  0,

	// Layer 1: Codec (with merged ACL), Observability, Config, Auth, Idempotency, Audit, Flags, Lifecycle & Resilience
	"codec":       1,
	"ctxmeta":     1,
	"logx":        1,
	"telemetry":   1,
	"config":      1,
	"eventbus":    1,
	"resilience":  1,
	"authx":       1,
	"idempotency": 1,
	"audit":       1,
	"feature":     1,
	"lifecycle":   1,

	// Layer 2: HTTP SDK Runtime & Wire Protocol
	"httpx":    2,
	"protocol": 2,

	// Layer 3: Pure Domain Models (must NEVER import Layer 2 transport or Layer 4 SPI/UI)
	"domain/tenant":  3,
	"domain/cluster": 3,
	"domain/catalog": 3,
	"domain/account": 3,
	"domain/order":   3,
	"domain/task":    3,

	// Layer 4: Platform SPI, Conformance Harness, Multi-Channel Notify & MyGo Client Bridge
	"spi/challenge": 4,
	"spi":           4,
	"spi/spitest":   4,
	"notify":        4,
	"client":        4,
}

func TestArchitectureZeroExternalDependencies(t *testing.T) {
	raw, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for lineNo, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "require ") || trimmed == "require (" {
			t.Fatalf("go.mod line %d introduces external dependency (%q); tix-shared must remain pure stdlib",
				lineNo+1, trimmed)
		}
	}
}

func TestArchitectureLayeredDAGNoCGOAndDocComments(t *testing.T) {
	fset := token.NewFileSet()
	discoveredPkgs := make(map[string]bool)
	pkgHasDoc := make(map[string]bool)

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name != "." && (strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}

		relDir := filepath.ToSlash(filepath.Dir(path))
		if relDir == "." {
			relDir = ""
		}
		isTestFile := strings.HasSuffix(path, "_test.go")

		fileAST, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}

		if !isTestFile {
			discoveredPkgs[relDir] = true
			if fileAST.Doc != nil && strings.TrimSpace(fileAST.Doc.Text()) != "" {
				pkgHasDoc[relDir] = true
			}
		}

		srcLayer, known := packageLayers[relDir]
		if !known {
			t.Errorf("unregistered package %q: add it to packageLayers in arch_test.go", relDir)
			return nil
		}

		for _, imp := range fileAST.Imports {
			impPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			// 1. Strict CGO_ENABLED=0 invariant: forbid `import "C"` everywhere.
			if impPath == "C" {
				t.Errorf("%s imports \"C\"; CGO is strictly forbidden in tix-shared", path)
			}

			if isTestFile {
				continue
			}

			// 2. Enforce layered dependency rules on internal imports.
			if impPath == modulePrefix || strings.HasPrefix(impPath, modulePrefix+"/") {
				targetPkg := strings.TrimPrefix(strings.TrimPrefix(impPath, modulePrefix), "/")
				dstLayer, ok := packageLayers[targetPkg]
				if !ok {
					t.Errorf("%s imports unregistered internal package %q", path, targetPkg)
					continue
				}
				if srcLayer == 0 {
					t.Errorf("Layer 0 package %q (%s) must have zero internal imports, found %q",
						relDir, path, targetPkg)
				}
				if dstLayer > srcLayer {
					t.Errorf("upward layer violation in %s: %q (Layer %d) imports %q (Layer %d)",
						path, relDir, srcLayer, targetPkg, dstLayer)
				}
				if srcLayer == 3 && dstLayer != 0 && dstLayer != 3 {
					t.Errorf("domain purity violation in %s: domain package %q (Layer 3) must only import Layer 0 primitives or Layer 3 domain models, found %q (Layer %d)",
						path, relDir, targetPkg, dstLayer)
				}
			}
		}

		// 3. Enforce credential redaction safety on JSON-tagged DTO fields in domain/wire packages.
		if !isTestFile && (strings.HasPrefix(relDir, "domain/") || relDir == "protocol" || relDir == "client" || relDir == "notify") {
			inspectDTOCredentialSafety(t, path, fileAST)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir failed: %v", err)
	}

	for pkg := range discoveredPkgs {
		if !pkgHasDoc[pkg] {
			t.Errorf("package %q is missing a GoDoc package comment (// Package ...)", pkg)
		}
	}
}

var forbiddenPlainStringFieldTokens = []string{
	"password",
	"secret",
	"privatekey",
	"sessdata",
}

func inspectDTOCredentialSafety(t *testing.T, path string, fileAST *ast.File) {
	t.Helper()
	for _, decl := range fileAST.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || !ts.Name.IsExported() {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok || st.Fields == nil {
				continue
			}
			for _, field := range st.Fields.List {
				if field.Tag == nil || !strings.Contains(field.Tag.Value, "json:") {
					continue
				}
				ident, isPlainIdent := field.Type.(*ast.Ident)
				if !isPlainIdent || ident.Name != "string" {
					continue
				}
				for _, name := range field.Names {
					lower := strings.ToLower(name.Name)
					if strings.Contains(lower, "hash") || strings.Contains(lower, "masked") {
						continue
					}
					for _, bad := range forbiddenPlainStringFieldTokens {
						if strings.Contains(lower, bad) {
							t.Errorf("%s: exported JSON field %s.%s uses plain string for sensitive data; use secret.String or secret.Envelope",
								path, ts.Name.Name, name.Name)
						}
					}
				}
			}
		}
	}
}
