//go:build !windows

package adapter

import (
	"os"
	"testing"
)

func makeDirLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %s -> %s: %v", link, target, err)
	}
}

func tryFileSymlink(target, link string) error {
	return os.Symlink(target, link)
}
