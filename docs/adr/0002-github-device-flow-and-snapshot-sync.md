# GitHub Device Flow Auth and Single-Commit Snapshot Sync

GoPaste authenticates GitHub sync using OAuth Device Flow (storing tokens in `cx.Secrets()`) and syncs via the GitHub REST / Git Data API as a periodically compacted single-commit **Sync Snapshot** with optional client-side AES-256-GCM encryption. We chose this over browser-callback OAuth (which requires hosting a backend/Worker to protect `client_secret`) and over shelling out to local `git` (which requires a local `git` install and retains deleted image blobs forever in `.git` history).

## Considered Options

- **Browser redirect OAuth (`cx.AuthSession` + GitHub App + Cloudflare Worker)**: Rejected to avoid hosting any backend proxy and to avoid user distrust from granting permissions to a third-party hosted GitHub App.
- **Manual Personal Access Token (PAT) entry**: Rejected as too technical for ordinary users.
- **Local `git commit && git push`**: Rejected because it requires `git` on the user's machine and never reclaims storage when rolling retention deletes expired screenshots.

## Consequences

- Zero backend infrastructure is required; the user only pastes an auto-copied 8-character code once in the browser.
- Automatic background sync covers `Text`, `Link`, and `Image` Clips up to a per-image size cap; `Video` and `File` Clips stay local path references by default while exposing an explicit manual upload seam with pre-upload size validation.
