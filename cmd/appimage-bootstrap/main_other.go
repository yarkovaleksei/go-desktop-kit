//go:build !linux

package main

import (
	"fmt"
	"os"
)

// run на других ОС: AppImage и AppArmor бывают только на Linux.
func run([]string) int {
	fmt.Fprintln(os.Stderr, "appimage-bootstrap работает только на Linux")
	return 1
}
