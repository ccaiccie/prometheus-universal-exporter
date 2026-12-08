package repository

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// plainVariablesTestsSet are the package variables of the code a test may
// assign, by directory and name, each with why: a version, which only the
// build sets otherwise and nothing but the test's own goroutine reads.
var plainVariablesTestsSet = map[string]string{
	".:version":                 "the version the build sets with -ldflags, which a test of the command line sets for its output",
	"internal/exporter:Version": "the version main sets at its start from its -ldflags one, which a test of the build info sets for its output",
}

// A package variable of the code that a test sets is read by work that can
// outlive the test, as a login going on after its request or a dial in the
// background, and another test's setting races with that read. So a test
// sets such a value through a hook.Var's Set, or empties a cache in place,
// and assigns no package variable of the code, of its own package or of
// another (DEVELOPMENT-TESTS.md, "Repeatable tests"): not even a hook.Var,
// whose assignment makes a new Var the code no longer shares. The variables
// a test may assign are plainVariablesTestsSet's.
func TestTestsSetNoPlainPackageVariable(t *testing.T) {
	const module = "github.com/eenchev/prometheus-universal-exporter"
	// vars are the package variables of the code, by package directory.
	vars := map[string]map[string]bool{}
	var tests []string
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != "." && (strings.HasPrefix(entry.Name(), ".") || slices.Contains([]string{"vendor", "third_party", "tools", "test"}, path) || strings.HasPrefix(entry.Name(), "zz_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			tests = append(tests, path)
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.VAR {
				for _, spec := range gen.Specs {
					for _, name := range spec.(*ast.ValueSpec).Names {
						if name.Name != "_" {
							if vars[dir] == nil {
								vars[dir] = map[string]bool{}
							}
							vars[dir][name.Name] = true
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(vars["internal/fetch"]) < 20 || len(tests) < 500 {
		t.Fatalf("%d variables of internal/fetch and %d test files were read; the reader has stopped finding them", len(vars["internal/fetch"]), len(tests))
	}
	allowedSet := map[string]bool{}
	for _, path := range tests {
		fset := token.NewFileSet()
		// The parser's resolution of names within the file: an assigned name
		// it does not resolve is the package's, declared in another file.
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Dir(path)
		imported := map[string]string{}
		for _, spec := range file.Imports {
			importPath, _ := strconv.Unquote(spec.Path.Value)
			rest, ok := strings.CutPrefix(importPath, module+"/")
			if !ok {
				continue
			}
			name := filepath.Base(rest)
			if spec.Name != nil {
				name = spec.Name.Name
			}
			imported[name] = rest
		}
		report := func(at token.Pos, dir, name string) {
			if _, allowed := plainVariablesTestsSet[filepath.ToSlash(dir)+":"+name]; allowed {
				allowedSet[filepath.ToSlash(dir)+":"+name] = true
				return
			}
			t.Errorf("%s: a test assigns %s, a package variable of %s; set it through a hook.Var's Set, or empty a cache in place (DEVELOPMENT-TESTS.md, \"Repeatable tests\")", fset.Position(at), name, dir)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok || assign.Tok != token.ASSIGN {
				return true
			}
			for _, lhs := range assign.Lhs {
				switch x := lhs.(type) {
				case *ast.Ident:
					//nolint:staticcheck // Obj is the parser's resolution within the file, all this needs.
					if x.Obj == nil && vars[dir][x.Name] && !strings.HasSuffix(file.Name.Name, "_test") {
						report(x.Pos(), dir, x.Name)
					}
				case *ast.SelectorExpr:
					if pkg, ok := x.X.(*ast.Ident); ok {
						//nolint:staticcheck // as above
						if other, ok := imported[pkg.Name]; ok && pkg.Obj == nil && vars[other][x.Sel.Name] {
							report(x.Pos(), other, x.Sel.Name)
						}
					}
				}
			}
			return true
		})
	}
	for name := range plainVariablesTestsSet {
		if !allowedSet[name] {
			t.Errorf("no test sets %s, which plainVariablesTestsSet allows; remove it, or the reader has stopped finding assignments", name)
		}
	}
}
