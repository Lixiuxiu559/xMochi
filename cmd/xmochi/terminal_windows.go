//go:build windows

package main

import (
	"os"
	"syscall"
)

// isTerminalFile checks for a live Windows console handle (including ConPTY).
// NUL and redirected pipes/files fail GetConsoleMode.
func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}
