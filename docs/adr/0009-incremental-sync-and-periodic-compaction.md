# Incremental Sync Commits and Periodic Orphan Compaction

GoPaste replaces per-push orphan single-commit rewrites with incremental Git commits (`base_tree` referencing the remote `HEAD` tree, `parents: [headCommitSHA]`, explicit `"sha": null` deletion entries for removed `media/*` blobs, and non-force ref updates) for ordinary **Sync Snapshot** pushes, while running orphan single-commit compaction (`no base_tree`, `parents: []`, `force: true`) only on initial branch creation, explicit forced rewrites (encryption boundary transitions or forgotten-passphrase resets), format mismatches (`snapshot.enc` vs `snapshot.json`), or configurable commit-count and cumulative deleted-media thresholds.

We chose this over continuing to force-rewrite an orphan commit on every sync because per-push orphan commits make GitHub's commit history diff every push against an empty repository (appearing to re-add every unchanged `media/*` blob), and force-updating on ordinary pushes can silently overwrite a concurrent commit from another device.

## Considered Options

- **Keep per-push orphan single-commit rewrites**: Rejected because commit diffs become unreadable on GitHub, every push resends the entire tree entry list, and `force: true` discards concurrent pushes from another device.
- **Pure incremental history with no compaction**: Rejected because deleted `media/*` blobs dropped by rolling storage-cap retention or graded delete would remain reachable in Git history indefinitely, growing the **Sync Repository** without bound.
- **Walk commit history via GitHub API to decide compaction**: Rejected because traversing parent commits consumes extra API quota and latency; lightweight counters stored directly in the **Sync Snapshot** require zero extra requests.

## Consequences

- Ordinary pushes send only newly uploaded `media/*` blobs, the updated **Sync Snapshot**, and explicit `"sha": null` deletion entries for removed `media/*` blobs while leaving manually uploaded `uploads/*` blobs untouched.
- `Snapshot` adds two optional metadata fields—`commits_since_compact` and `deleted_media_since_compact`—reset to `0` on every orphan compaction and incremented on incremental commits and media deletions; missing counters on existing single-commit snapshots default to `0` and are ignored during canonical no-op equality checks.
- Compaction triggers automatically when `commits_since_compact + 1 >= CompactCommitThreshold` (default `50`) or `deleted_media_since_compact + len(removedMedia) >= CompactDeletedMediaThreshold` (default `20`), and immediately on initial branch creation, opposite snapshot format presence, or `ForceRewriteSnapshot` (encryption enable/disable transitions and forgotten-passphrase resets).
- No-op push skipping runs before threshold compaction checks, so repeated syncs with no effective **Clip History** changes do not trigger empty commits or unnecessary compactions.
- Non-force ref updates rejected as non-fast-forward (for example HTTP `422` when another device pushed concurrently) invalidate the local pull cache and return an error without force-overwriting the remote branch, allowing the next sync cycle to pull, merge, and retry safely.
- Manually uploaded `uploads/*` files remain preserved across both incremental `base_tree` pushes and periodic orphan compactions.
