//go:build windows

package store

// The server runs on Linux; on Windows (tests only) the free space is unknown.
func diskUsage(string) Disk { return Disk{} }
