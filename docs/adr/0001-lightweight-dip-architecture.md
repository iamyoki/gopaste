# Lightweight DIP Architecture with bbolt

GoPaste keeps its core clipboard domain, use cases, and port interfaces in a pure-Go package (`internal/domain/clip`), backed locally by `go.etcd.io/bbolt` plus content-addressed media files on disk. We chose this over heavy tactical DDD, pure-Go SQLite, and flat JSON storage to keep binary overhead minimal (~0.5 MB vs ~7–12 MB for pure-Go SQLite) while retaining ACID local storage, easy testability, and clean seams for future CLI/Agent access.

## Considered Options

- **Pure-Go SQLite (`ncruces/go-sqlite3` / `modernc.org/sqlite`)**: Rejected because embedded Wasm or transpiled C adds ~7–12 MB to the desktop binary, clashing with our minimalist size goal.
- **Zero-dependency flat JSON file store**: Rejected because `bbolt` trades a negligible ~0.5 MB footprint for battle-tested ACID transactions and lower implementation complexity.
- **Full tactical DDD + 4-layer Clean Architecture**: Rejected because aggregates, domain events, and mapping layers add unnecessary boilerplate for a minimalist utility.
- **NSGo `cx.Storage()` key-value store**: Rejected because it is UI-coupled and unsuitable as the primary store for future CLI/Agent access.

## Consequences

- Local storage, GitHub sync, and OS-specific capabilities (clipboard capture, OCR, Auto-Paste) sit behind small interfaces in `internal/domain/clip`.
- Because `bbolt` holds an exclusive file lock while open, a future Skill + CLI entry point will talk to the running tray process over local IPC (giving live UI refresh) and fall back to opening `bbolt` directly when the GUI is not running.
