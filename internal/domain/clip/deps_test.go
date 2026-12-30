package clip_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestArchitectureDependencyBoundaries(t *testing.T) {
	fset := token.NewFileSet()

	checkDir := func(dir string, validate func(file, imp string)) {
		t.Helper()
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if parseErr != nil {
				return parseErr
			}
			for _, spec := range f.Imports {
				imp, unqErr := strconv.Unquote(spec.Path.Value)
				if unqErr != nil {
					return unqErr
				}
				validate(filepath.ToSlash(path), imp)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	// Core domain must stay pure Go: no host OS/network I/O, UI, storage, or outer adapters.
	forbiddenCore := []string{
		"os",
		"os/exec",
		"net/http",
		"github.com/nsgo-dev/nsgo",
		"go.etcd.io/bbolt",
		"gopaste/internal/storage",
		"gopaste/internal/sync",
		"gopaste/internal/platform",
		"gopaste/internal/ui",
		"gopaste/internal/locales",
	}
	checkDir(".", func(file, imp string) {
		for _, bad := range forbiddenCore {
			if imp == bad || strings.HasPrefix(imp, bad+"/") {
				t.Errorf("core domain file %s must not import %q", file, imp)
			}
		}
	})

	// Automatically discover outer packages under internal/ (excluding domain/clip
	// and locales). Direct children under storage/ and sync/ are isolated from each
	// other (e.g. storage/bbolt vs storage/memory) so new adapters cannot bypass DIP.
	repoRoot := filepath.Join("..", "..", "..")
	internalDir := filepath.Join(repoRoot, "internal")
	outer := make(map[string]string)
	err := filepath.WalkDir(internalDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(internalDir, filepath.Dir(path))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." || rel == "domain/clip" || strings.HasPrefix(rel, "domain/clip/") || rel == "locales" || strings.HasPrefix(rel, "locales/") {
			return nil
		}
		parts := strings.Split(rel, "/")
		group := parts[0]
		if (parts[0] == "storage" || parts[0] == "sync") && len(parts) >= 2 {
			group = parts[0] + "/" + parts[1]
		}
		outer[group] = "gopaste/internal/" + group
		return nil
	})
	if err != nil {
		t.Fatalf("discover internal outer packages: %v", err)
	}
	if len(outer) == 0 {
		t.Fatal("expected at least one outer package under internal/")
	}
	for name, selfPkg := range outer {
		dir := filepath.Join(internalDir, filepath.FromSlash(name))
		checkDir(dir, func(file, imp string) {
			for otherName, otherPkg := range outer {
				if otherPkg == selfPkg {
					continue
				}
				if imp == otherPkg || strings.HasPrefix(imp, otherPkg+"/") {
					t.Errorf("outer package %s (%s) must not import %s (%q)", name, file, otherName, imp)
				}
			}
			if selfPkg != "gopaste/internal/ui" && (imp == "gopaste/internal/locales" || strings.HasPrefix(imp, "gopaste/internal/locales/")) {
				t.Errorf("outer package %s (%s) must not import internal/locales (%q)", name, file, imp)
			}
		})
	}
}
