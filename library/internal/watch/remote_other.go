//go:build !linux

package watch

// The library runs in the Linux image; elsewhere every folder is watched.
func isRemote(string) bool { return false }
