//go:build windows

package app

func testProcessAlive(pid int) bool { return false }
