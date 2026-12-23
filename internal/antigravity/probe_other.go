//go:build !windows

package antigravity

func defaultHasActiveCandidate(_ string) bool { return true }
