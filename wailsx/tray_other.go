//go:build !linux

package wailsx

// trayAvailable: в Windows и macOS трей есть всегда.
func trayAvailable() bool { return true }
