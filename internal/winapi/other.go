//go:build !windows

// Package winapi holds small Windows-only filesystem and process helpers used
// by the cross-platform adapters. On non-Windows platforms this placeholder
// keeps the package buildable; callers only import it from Windows files.
package winapi
