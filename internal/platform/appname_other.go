//go:build !windows

package platform

// ResolveAppName returns fallback unchanged outside Windows.
func ResolveAppName(_, fallback string) string {
	return fallback
}
