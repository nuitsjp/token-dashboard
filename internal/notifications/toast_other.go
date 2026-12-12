//go:build !windows

package notifications

// SendWindowsToast is a no-op on non-Windows platforms.
func SendWindowsToast(string, Event) {}
