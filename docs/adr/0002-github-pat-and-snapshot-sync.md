# GitHub PAT Auth and Snapshot Sync

> Superseded in part by [ADR-0006](0006-single-repo-fine-grained-github-auth-and-notifications.md): GitHub authorization now uses a single-repository fine-grained personal access token limited to a private repository, repositories are no longer auto-created, and transient alerts use OS System Notifications. The Sync Snapshot format, GitHub REST / Git Data API transfer, and encryption model described below remain in effect.
>
> Superseded in part by [ADR-0009](0009-incremental-sync-and-periodic-compaction.md): ordinary **Sync Snapshot** pushes now use incremental Git commits (`base_tree`, `parents: [headCommitSHA]`, explicit `null`-SHA deletions, `force: false`), while orphan single-commit compaction runs only on initial branch creation, forced rewrites, or configurable commit/deleted-media thresholds.

This ADR governs GoPaste's GitHub REST / Git Data API **Sync Snapshot** format, opt-in client-side AES-256-GCM encryption (default off), unified `10 MiB` media cap, and rate-limiting rules for a private **Sync Repository**. It was originally paired with a public GitHub OAuth App Device Flow (embedded public `ClientID`, non-expiring token stored in `cx.Secrets()`, optional auto-created private repo) and per-push single-commit compaction, both since superseded by single-repository fine-grained PAT **GitHub Authorization** ([ADR-0006](0006-single-repo-fine-grained-github-auth-and-notifications.md)) and incremental commits with periodic orphan compaction ([ADR-0009](0009-incremental-sync-and-periodic-compaction.md)). We chose the REST / Git Data API over shelling out to local `git` (which requires a local `git` install and retains deleted image blobs forever in `.git` history).

## Considered Options

- **GitHub App (Device Flow + fine-grained `repository_creation:write`)**: Deferred because it forces users through an extra browser install step and requires single-use `refresh_token` rotation for 8-hour tokens, hurting zero-friction personal onboarding.
- **Browser redirect OAuth (`cx.AuthSession` + GitHub App + Cloudflare Worker)**: Rejected to avoid hosting any backend proxy and to avoid user distrust from granting permissions to a third-party hosted GitHub App.
- **Manual Personal Access Token (PAT) entry**: Rejected as too technical for ordinary users.
- **Local `git commit && git push`**: Rejected because it requires `git` on the user's machine and never reclaims storage when rolling retention deletes expired screenshots.

## Consequences

- Zero backend infrastructure is required; the user pastes an auto-copied 8-character code once in the browser and optionally names the private sync repo to create.
- Because the target repository is private, client-side AES-256-GCM encryption is **off by default** and opt-in in Settings with three explicit transitions:
  - **Plaintext → Encrypted**: saving a passphrase force-compacts the remote branch to `snapshot.enc` (and encrypted `media/*`), dropping prior plaintext blobs with an orphan single commit.
  - **Encrypted → Plaintext**: requires user confirmation, force-compacts back to `snapshot.json`, and clears the keychain passphrase.
  - **Forgotten passphrase**: decryption failure offers either re-entering the passphrase or a confirmed reset overwriting the remote snapshot from local **Clip History**.
- Automatic background sync enforces a 10 s debounce, a 60 s minimum interval, and `403`/`429` `Retry-After` backoff to stay well inside GitHub secondary rate limits; manual sync bypasses the 60 s throttle with a 3 s cooldown.
- Automatic background sync covers `Text`, `Link`, `Color`, and `Image` **Clips** up to a unified **10 MiB** cap (matching the manual upload cap for `Video`, `Audio`, and `File` **Clips**, keeping base64 + optional AES-256-GCM encryption envelope expansion safely within GitHub's limits).
- Sync is incremental by content hash: Push reads the current remote Tree once and reuses unchanged `media/*` and `uploads/*` blob SHAs (skipping re-encryption and re-upload except on explicit `ForceRewriteSnapshot` encryption transitions); Pull short-circuits when the remote `HEAD` commit SHA is unchanged and skips downloading images already present in local `MediaStore` via `clip.MediaLookup`. New blob uploads/downloads run with bounded concurrency (3 workers).
