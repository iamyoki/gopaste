# Storage-Cap Retention and In-Memory Incognito Mode Boundary

GoPaste replaces dual item-count and age-based retention (`max_items` / `max_days`) with a single storage-cap policy measured over `gopaste.db` + `media/` (tiers: 50 MB, 100 MB, 200 MB default, 500 MB, 1 GB, unlimited) inside the consolidated Data settings section, and adds an **Incognito Mode** backed by a fresh, empty in-memory store with zero disk writes and sync disabled. We deliberately keep **Incognito Mode** scoped to GoPaste's own storage and sync without attempting to block `Ctrl+C`/`Cmd+C`, write-back sensitive-format spoofing, or delete items from Windows Win+V history, because a user-space desktop app cannot prevent foreground applications from writing to the **System Clipboard** or stop third-party clipboard listeners racing on the same OS notifications.

## Considered Options

- **Keep `max_items` + `max_days` alongside a storage cap**: Rejected because three interacting limits confuse users and do not match the mental model of disk budget management.
- **Auto-delete captured content from Windows Win+V via WinRT (`Clipboard.DeleteItemFromHistory`)**: Rejected for now. Although `DualApiPartition` allows unpackaged Win32 apps to call it on Windows 10/11 (1809+), it cannot delete pinned Win+V entries, requires clipboard history to be enabled, does nothing for third-party managers (Ditto, CopyQ, Paste) or macOS, cannot beat millisecond race windows, and adds WinRT COM interop complexity.
- **Immediate **System Clipboard** clear after capture**: Rejected because it breaks ordinary `Ctrl+V` workflows outside GoPaste, races with other `AddClipboardFormatListener` subscribers, and breaks delayed rendering.
- **Global `Ctrl+C`/`Cmd+C` keyboard hook interception**: Rejected as disproportionate (misses context-menu copy, JS clipboard APIs, and elevated windows under UIPI, and risks antivirus alerts), inconsistent with ADR-0005 and ADR-0007.

## Consequences

- Existing `max_items` and `max_days` JSON fields remain tolerated during settings deserialization but no longer drive eviction; upgraded installs fall back to the 200 MB default cap.
- `bbolt` does not automatically shrink `gopaste.db` after deletes, so large deletes/prunes trigger compaction to keep reported disk usage aligned with retained data.
- **Pinned Clips** stay exempt from storage-cap rolling eviction and time-range deletes (`1h` / `1d` / `7d` / `30d+`); only confirmed **Delete all** removes **Pinned Clips**. If **Pinned Clips** alone exceed the configured cap, GoPaste keeps them and shows an inline notice in the Data section.
- File-backed `Image` **Clips** up to 10 MiB are also cached into `media/` on capture so temporary source cleanup (such as chat app temp directories) does not leave broken entries; existing missing-file entries render compact placeholders with disabled open/save/reveal controls.
- During **Incognito Mode**, GoPaste skips writes to `gopaste.db`, `media/`, `appicons/`, and `gopaste-drag-export/`, hides the sync button, and disables tray sync. Always starts in normal mode with empty incognito memory; exiting clears the in-memory store (prompting for confirmation only when non-empty).
- Manual-upload kinds (`Video`, `Audio`, `File`) track per-clip upload timestamps instead of inheriting the global **Sync Snapshot** `lastSyncedAt`.
