// Command releasecheck validates that a release Git tag matches nsgo.yaml's
// version and extracts the corresponding section from CHANGELOG.md.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	semverRe     = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)
	linkRefDefRe = regexp.MustCompile(`^\[[^\]]+\]:\s+https?://`)
)

type options struct {
	tag           string
	nsgoPath      string
	changelogPath string
	notesOut      string
	prevTag       string
	repo          string
	githubOutput  string
}

type result struct {
	version    string
	tag        string
	prerelease bool
	notes      string
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "releasecheck: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("releasecheck", flag.ContinueOnError)
	var opt options
	fs.StringVar(&opt.tag, "tag", "", "release git tag (e.g. v0.1.0)")
	fs.StringVar(&opt.nsgoPath, "nsgo", "cmd/gopaste/nsgo.yaml", "path to nsgo.yaml")
	fs.StringVar(&opt.changelogPath, "changelog", "CHANGELOG.md", "path to CHANGELOG.md")
	fs.StringVar(&opt.notesOut, "notes-out", "", "optional path to write extracted release notes")
	fs.StringVar(&opt.prevTag, "prev-tag", "", "optional previous release tag for Full Changelog compare link")
	fs.StringVar(&opt.repo, "repo", "", "optional GitHub owner/repo for Full Changelog compare link")
	fs.StringVar(&opt.githubOutput, "github-output", "", "optional GitHub Actions GITHUB_OUTPUT file to append metadata")
	if err := fs.Parse(args); err != nil {
		return err
	}

	res, err := checkRelease(opt)
	if err != nil {
		return err
	}

	if opt.notesOut != "" {
		if err := os.WriteFile(opt.notesOut, []byte(res.notes), 0o644); err != nil {
			return fmt.Errorf("write notes %s: %w", opt.notesOut, err)
		}
	}

	if opt.githubOutput != "" {
		f, err := os.OpenFile(opt.githubOutput, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("open github-output %s: %w", opt.githubOutput, err)
		}
		_, writeErr := fmt.Fprintf(f, "version=%s\ntag=%s\nprerelease=%t\n", res.version, res.tag, res.prerelease)
		closeErr := f.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return fmt.Errorf("write github-output %s: %w", opt.githubOutput, err)
		}
	}

	return nil
}

func checkRelease(opt options) (result, error) {
	tag := strings.TrimSpace(opt.tag)
	if tag == "" {
		return result{}, errors.New("missing required -tag flag")
	}
	if !strings.HasPrefix(tag, "v") {
		return result{}, fmt.Errorf("tag %q must start with 'v'", tag)
	}

	nsgoData, err := os.ReadFile(opt.nsgoPath)
	if err != nil {
		return result{}, fmt.Errorf("read %s: %w", opt.nsgoPath, err)
	}
	version, err := parseNSGoVersion(string(nsgoData))
	if err != nil {
		return result{}, fmt.Errorf("%s: %w", opt.nsgoPath, err)
	}

	matches := semverRe.FindStringSubmatch(version)
	if matches == nil {
		return result{}, fmt.Errorf("invalid SemVer version %q in %s", version, opt.nsgoPath)
	}

	expectedTag := "v" + version
	if tag != expectedTag {
		return result{}, fmt.Errorf("tag %q does not match %s version %q (expected %q)", tag, opt.nsgoPath, version, expectedTag)
	}

	changelogData, err := os.ReadFile(opt.changelogPath)
	if err != nil {
		return result{}, fmt.Errorf("read %s: %w", opt.changelogPath, err)
	}
	notes, err := extractChangelogSection(string(changelogData), version)
	if err != nil {
		return result{}, fmt.Errorf("%s: %w", opt.changelogPath, err)
	}

	prevTag := strings.TrimSpace(opt.prevTag)
	repo := strings.Trim(strings.TrimSpace(opt.repo), "/")
	if prevTag != "" && repo != "" {
		notes = strings.TrimRight(notes, "\n") +
			fmt.Sprintf("\n\n**Full Changelog**: https://github.com/%s/compare/%s...%s\n", repo, prevTag, tag)
	}

	return result{
		version:    version,
		tag:        tag,
		prerelease: matches[4] != "",
		notes:      notes,
	}, nil
}

func parseNSGoVersion(content string) (string, error) {
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "version:") {
			continue
		}
		val := strings.TrimSpace(strings.TrimPrefix(line, "version:"))
		if idx := strings.Index(val, "#"); idx >= 0 {
			val = strings.TrimSpace(val[:idx])
		}
		val = strings.Trim(val, `"'`)
		if val == "" {
			return "", errors.New("version field is empty")
		}
		return val, nil
	}
	return "", errors.New("missing top-level version field")
}

func extractChangelogSection(content, version string) (string, error) {
	prefix := "## [" + version + "]"
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	start := -1
	for i, line := range lines {
		if line == prefix || strings.HasPrefix(line, prefix+" ") {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return "", fmt.Errorf("missing section %q", prefix)
	}

	var body []string
	for i := start; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "## ") || linkRefDefRe.MatchString(line) {
			break
		}
		body = append(body, line)
	}

	for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
		body = body[1:]
	}
	for len(body) > 0 && strings.TrimSpace(body[len(body)-1]) == "" {
		body = body[:len(body)-1]
	}
	if len(body) == 0 {
		return "", fmt.Errorf("section %q is empty", prefix)
	}

	return strings.Join(body, "\n") + "\n", nil
}
