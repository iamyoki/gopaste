package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSingleLineTextSetsEllipsizeMode enforces the docs/agents/nsgo-gotchas.md
// rule: every core.Text with MaxLines: 1 must explicitly set EllipsizeMode (or
// AdjustsFontSizeToFit) so long strings truncate gracefully instead of clipping.
func TestSingleLineTextSetsEllipsizeMode(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !isCoreTextType(lit.Type) {
				return true
			}
			var maxLinesOne, hasEllipsize, hasAdjusts bool
			for _, elt := range lit.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if !ok {
					continue
				}
				switch key.Name {
				case "MaxLines":
					if bl, ok := kv.Value.(*ast.BasicLit); ok && bl.Kind == token.INT && bl.Value == "1" {
						maxLinesOne = true
					}
				case "EllipsizeMode":
					hasEllipsize = true
				case "AdjustsFontSizeToFit":
					hasAdjusts = true
				}
			}
			if maxLinesOne && !hasEllipsize && !hasAdjusts {
				pos := fset.Position(lit.Pos())
				t.Errorf("%s:%d: core.Text with MaxLines: 1 must set EllipsizeMode (e.g. core.EllipsizeTail) or AdjustsFontSizeToFit", name, pos.Line)
			}
			return true
		})
	}
}

func isCoreTextType(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "core" && sel.Sel.Name == "Text"
}
