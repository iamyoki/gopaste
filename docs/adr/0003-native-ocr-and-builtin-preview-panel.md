# Built-in Preview Panel and OS-Native Offline OCR

GoPaste renders **Preview Panel** previews (triggered by `Space` or clicking media content) in its own lightweight NSGo `desktop.OpenWindow` (`TitleBarHidden` + `WindowMaterialPopover`), keeps the main panel on `desktop.OpenPanel` (off the Windows taskbar) with custom 8-way resize handles and a remembered size, reserves `desktop.QuickLook` as an optional system preview action for `File` **Clips**, and extracts **OCR Text** asynchronously using OS-native offline APIs (macOS Apple Vision via `purego`, Windows WinRT `Windows.Media.Ocr.OcrEngine`). We chose this split because `OpenPanel` avoids taskbar clutter for the tray switcher while `OpenWindow` gives the **Preview Panel** native resize, minimize/maximize/double-click maximize, unified rounded chrome, wheel zoom with drag pan, `DragFiles` drag-out, and `SaveFile` export—and because Windows `desktop.QuickLook` lacks consistent format coverage and cannot host our interactive OCR UI, while OS-native OCR keeps the binary free of 15–50 MB bundled models.

## Considered Options

- **Main panel as `desktop.OpenWindow`**: Rejected because showing a taskbar button whenever the quick switcher pops up breaks its lightweight tray-panel feel.
- **Preview Panel as `desktop.OpenPanel`**: Rejected because `WS_POPUP` panels lack native 8-way resize, minimize/maximize, double-click maximize, and matching rounded window chrome.
- **`desktop.QuickLook` as the sole previewer**: Rejected due to inconsistent Windows format coverage and inability to show interactive OCR results inside the preview.
- **Bundled offline OCR engine (Tesseract / RapidOCR)**: Rejected due to heavy binary/model size overhead and cgo friction under NSGo's default `CGO_ENABLED=0` builds.
- **Cloud / LLM Vision OCR**: Rejected because it breaks local-first privacy and requires network access and API keys.

## Consequences

- `Text`, `Link`, `Color`, `Image` (with interactive **OCR Text**, wheel zoom, drag pan), `Video` (via `core.Video`), and `Audio` preview identically on Windows and macOS with native file drag-out and save-as export.
- **Live Text** image-overlay cross-line selection (using WinRT `OcrWord.BoundingRect` and Apple Vision `boundingBoxForRange:`, sorted in visual reading order) is shipped inside **Preview Panel**, while preserving drag-to-pan on blank image areas.
- On Windows, OCR accuracy for a language depends on the corresponding Windows OCR language pack being installed.
