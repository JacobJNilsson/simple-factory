package safegit_test

// Only internal/safegit starts git.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlySafegitStartsGit(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if strings.HasPrefix(rel, filepath.Join("internal", "safegit")+string(filepath.Separator)) {
				return nil
			}
			if startsGit(t, path) {
				t.Errorf("%s starts git, but only internal/safegit may", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// startsGit reports whether the Go file at path calls exec.Command or exec.CommandContext with the literal program "git".
func startsGit(t *testing.T, path string) bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && runsGit(call) {
			found = true
		}
		return true
	})
	return found
}

// programArg maps each exec function that starts a program to the index of its program argument.
var programArg = map[string]int{"Command": 0, "CommandContext": 1}

// runsGit reports whether call is exec.Command or exec.CommandContext with the literal program "git".
func runsGit(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, isIdent := sel.X.(*ast.Ident)
	i, starts := programArg[sel.Sel.Name]
	if !isIdent || pkg.Name != "exec" || !starts || len(call.Args) <= i {
		return false
	}
	lit, ok := call.Args[i].(*ast.BasicLit)
	return ok && lit.Kind == token.STRING && lit.Value == `"git"`
}
