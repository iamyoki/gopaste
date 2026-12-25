package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleChangelog = `# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]

### Added
- Pending work.

## [0.2.0-beta.1] - 2026-12-30

### Added
- Beta preview feature.

## [0.1.0] - 2026-12-26

### Added
- First release feature A.
- First release feature B.

### Fixed
- Fixed initial bug.

[Unreleased]: https://github.com/iamyoki/gopaste/compare/v0.2.0-beta.1...HEAD
[0.2.0-beta.1]: https://github.com/iamyoki/gopaste/compare/v0.1.0...v0.2.0-beta.1
[0.1.0]: https://github.com/iamyoki/gopaste/releases/tag/v0.1.0
`

func writeFixture(t *testing.T, nsgoContent, changelogContent string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	nsgoPath := filepath.Join(dir, "nsgo.yaml")
	changelogPath := filepath.Join(dir, "CHANGELOG.md")
	if err := os.WriteFile(nsgoPath, []byte(nsgoContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changelogPath, []byte(changelogContent), 0o644); err != nil {
		t.Fatal(err)
	}
	return nsgoPath, changelogPath
}

func TestValidateAndExtractStableRelease(t *testing.T) {
	nsgoPath, changelogPath := writeFixture(t, "name: gopaste\nversion: 0.1.0 # current\n", sampleChangelog)
	res, err := checkRelease(options{
		tag:           "v0.1.0",
		nsgoPath:      nsgoPath,
		changelogPath: changelogPath,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.version != "0.1.0" || res.tag != "v0.1.0" || res.prerelease {
		t.Fatalf("unexpected result metadata: %+v", res)
	}
	want := "### Added\n- First release feature A.\n- First release feature B.\n\n### Fixed\n- Fixed initial bug.\n"
	if res.notes != want {
		t.Fatalf("notes mismatch:\ngot:\n%q\nwant:\n%q", res.notes, want)
	}
}

func TestPrereleaseDetection(t *testing.T) {
	for _, ver := range []string{"0.2.0-alpha.1", "0.2.0-beta.1", "0.2.0-rc.1"} {
		t.Run(ver, func(t *testing.T) {
			cl := "## [" + ver + "] - 2026-12-30\n\n### Added\n- Pre feature.\n"
			nsgoPath, changelogPath := writeFixture(t, "version: \""+ver+"\"\n", cl)
			res, err := checkRelease(options{
				tag:           "v" + ver,
				nsgoPath:      nsgoPath,
				changelogPath: changelogPath,
			})
			if err != nil {
				t.Fatalf("unexpected error for %s: %v", ver, err)
			}
			if !res.prerelease {
				t.Fatalf("expected prerelease=true for %s", ver)
			}
		})
	}
}

func TestValidationErrors(t *testing.T) {
	cases := []struct {
		name      string
		tag       string
		nsgo      string
		changelog string
		wantErr   string
	}{
		{
			name:      "mismatched tag and nsgo version",
			tag:       "v0.2.0",
			nsgo:      "version: 0.1.0\n",
			changelog: sampleChangelog,
			wantErr:   "does not match",
		},
		{
			name:      "missing v prefix",
			tag:       "0.1.0",
			nsgo:      "version: 0.1.0\n",
			changelog: sampleChangelog,
			wantErr:   "v",
		},
		{
			name:      "missing changelog section",
			tag:       "v0.3.0",
			nsgo:      "version: 0.3.0\n",
			changelog: sampleChangelog,
			wantErr:   "missing section",
		},
		{
			name:      "empty changelog section",
			tag:       "v0.4.0",
			nsgo:      "version: 0.4.0\n",
			changelog: "## [0.4.0] - 2026-12-31\n\n\n## [0.1.0] - 2026-12-26\n\n### Added\n- Init.\n",
			wantErr:   "empty",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nsgoPath, changelogPath := writeFixture(t, tc.nsgo, tc.changelog)
			_, err := checkRelease(options{
				tag:           tc.tag,
				nsgoPath:      nsgoPath,
				changelogPath: changelogPath,
			})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}

func TestPrevTagAppendsFullChangelogAndWritesGitHubOutput(t *testing.T) {
	nsgoPath, changelogPath := writeFixture(t, "version: 0.2.0-beta.1\n", sampleChangelog)
	outDir := t.TempDir()
	notesPath := filepath.Join(outDir, "release-notes.md")
	ghOutputPath := filepath.Join(outDir, "github_output")

	err := run([]string{
		"-tag", "v0.2.0-beta.1",
		"-nsgo", nsgoPath,
		"-changelog", changelogPath,
		"-prev-tag", "v0.1.0",
		"-repo", "iamyoki/gopaste",
		"-notes-out", notesPath,
		"-github-output", ghOutputPath,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	notesBytes, err := os.ReadFile(notesPath)
	if err != nil {
		t.Fatal(err)
	}
	gotNotes := string(notesBytes)
	wantLink := "**Full Changelog**: https://github.com/iamyoki/gopaste/compare/v0.1.0...v0.2.0-beta.1"
	if !strings.Contains(gotNotes, wantLink) {
		t.Fatalf("expected notes to contain %q, got:\n%s", wantLink, gotNotes)
	}
	if strings.Contains(gotNotes, "First release feature A") {
		t.Fatalf("notes leaked previous version section:\n%s", gotNotes)
	}

	ghBytes, err := os.ReadFile(ghOutputPath)
	if err != nil {
		t.Fatal(err)
	}
	gotGH := string(ghBytes)
	for _, line := range []string{"version=0.2.0-beta.1", "tag=v0.2.0-beta.1", "prerelease=true"} {
		if !strings.Contains(gotGH, line) {
			t.Fatalf("expected github output to contain %q, got:\n%s", line, gotGH)
		}
	}
}
