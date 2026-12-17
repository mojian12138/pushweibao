//go:build unix

package instance

import (
	"path/filepath"
	"testing"
)

func TestAcquirePreventsSecondProcessAndReleasesOnClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db.lock")
	first, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Acquire(path); err == nil {
		second.Close()
		t.Fatal("second Acquire succeeded while the first lock was held")
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	third, err := Acquire(path)
	if err != nil {
		t.Fatalf("Acquire after Close: %v", err)
	}
	third.Close()
}
