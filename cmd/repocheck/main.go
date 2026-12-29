// Command repocheck runs repo hygiene checks that nsgo check does not cover:
// gofmt on tracked Go files (skipping generated hidden directories) and
// go mod tidy -diff.
package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	if err := checkGofmt("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := checkModTidy("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func checkGofmt(root string) error {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "dist" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("repocheck: walk go files: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	args := append([]string{"-l"}, files...)
	cmd := exec.Command("gofmt", args...)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("repocheck: gofmt failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if unformatted := strings.TrimSpace(out.String()); unformatted != "" {
		return fmt.Errorf("repocheck: gofmt needed for:\n%s", unformatted)
	}
	return nil
}

func checkModTidy(root string) error {
	cmd := exec.Command("go", "mod", "tidy", "-diff")
	cmd.Dir = root
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(out.String())
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			if detail != "" {
				detail += "\n"
			}
			detail += msg
		}
		if detail != "" {
			return fmt.Errorf("repocheck: go mod tidy -diff failed:\n%s", detail)
		}
		return fmt.Errorf("repocheck: go mod tidy -diff failed: %w", err)
	}
	return nil
}
