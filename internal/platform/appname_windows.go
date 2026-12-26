//go:build windows

package platform

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	versionDLL                 = windows.NewLazySystemDLL("version.dll")
	procGetFileVersionInfoSize = versionDLL.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfo     = versionDLL.NewProc("GetFileVersionInfoW")
	procVerQueryValue          = versionDLL.NewProc("VerQueryValueW")
)

func isGenericAppName(name string) bool {
	trimmed := strings.TrimSpace(name)
	return trimmed == "" || strings.EqualFold(trimmed, "electron")
}

// ResolveAppName replaces generic Windows shell descriptions (such as
// "Electron" for GitHub Desktop) with the executable's ProductName resource,
// falling back to the executable base filename when ProductName is missing.
func ResolveAppName(sourceID, fallback string) string {
	if !isGenericAppName(fallback) {
		return fallback
	}
	path := strings.TrimSpace(sourceID)
	if !filepath.IsAbs(path) {
		return fallback
	}
	if prod := readEXEProductName(path); !isGenericAppName(prod) {
		return prod
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if base != "" {
		return base
	}
	return fallback
}

func hex4(v uint16) string {
	const digits = "0123456789abcdef"
	return string([]byte{
		digits[(v>>12)&0xf],
		digits[(v>>8)&0xf],
		digits[(v>>4)&0xf],
		digits[v&0xf],
	})
}

func readEXEProductName(path string) string {
	if procGetFileVersionInfoSize.Find() != nil || procGetFileVersionInfo.Find() != nil || procVerQueryValue.Find() != nil {
		return ""
	}
	filePtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	size, _, _ := procGetFileVersionInfoSize.Call(uintptr(unsafe.Pointer(filePtr)), 0)
	if size == 0 {
		return ""
	}
	data := make([]byte, size)
	ok, _, _ := procGetFileVersionInfo.Call(uintptr(unsafe.Pointer(filePtr)), 0, size, uintptr(unsafe.Pointer(&data[0])))
	if ok == 0 {
		return ""
	}
	transPtr, err := windows.UTF16PtrFromString(`\VarFileInfo\Translation`)
	if err != nil {
		return ""
	}
	var block unsafe.Pointer
	var n uint32
	ok, _, _ = procVerQueryValue.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(transPtr)), uintptr(unsafe.Pointer(&block)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || n < 4 || block == nil {
		return ""
	}
	lang := *(*uint16)(block)
	codepage := *(*uint16)(unsafe.Add(block, 2))
	key := `\StringFileInfo\` + hex4(lang) + hex4(codepage) + `\ProductName`
	keyPtr, err := windows.UTF16PtrFromString(key)
	if err != nil {
		return ""
	}
	ok, _, _ = procVerQueryValue.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(keyPtr)), uintptr(unsafe.Pointer(&block)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || n == 0 || block == nil {
		return ""
	}
	return strings.TrimSpace(windows.UTF16ToString(unsafe.Slice((*uint16)(block), n)))
}
