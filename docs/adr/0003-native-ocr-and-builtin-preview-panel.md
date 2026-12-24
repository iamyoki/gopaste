# Built-in Preview Panel and OS-Native Offline OCR

GoPaste renders `Space` previews in its own lightweight NSGo **Preview Panel** (reserving `desktop.QuickLook` as an optional system preview action for `File` Clips) and extracts **OCR Text** asynchronously using OS-native offline APIs (macOS Apple Vision via `purego`, Windows WinRT `Windows.Media.Ocr.OcrEngine`). We chose this because Windows `desktop.QuickLook` depends on COM preview handlers that vanilla Windows often lacks for images and videos, cannot host our own OCR UI, and can steal focus from a `HideOnBlur` panel—while OS-native OCR keeps the binary free of 15–50 MB bundled models.

## Considered Options

- **`desktop.QuickLook` as the sole previewer**: Rejected due to inconsistent Windows format coverage and inability to show interactive OCR results inside the preview.
- **Bundled offline OCR engine (Tesseract / RapidOCR)**: Rejected due to heavy binary/model size overhead and cgo friction under NSGo's default `CGO_ENABLED=0` builds.
- **Cloud / LLM Vision OCR**: Rejected because it breaks local-first privacy and requires network access and API keys.

## Consequences

- `Text`, `Link`, `Image` (with interactive **OCR Text**), and `Video` (via `core.Video`) preview identically on Windows and macOS.
- On Windows, OCR accuracy for a language depends on the corresponding Windows OCR language pack being installed.
