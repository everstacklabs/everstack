package firecracker

import (
	"errors"
	"testing"
)

func TestCheckpointCapacityReservesConcurrentCopiesAndReleases(t *testing.T) {
	old := checkpointFreeBytes
	checkpointFreeBytes = func(string) (int64, error) { return 100, nil }
	t.Cleanup(func() { checkpointFreeBytes = old })
	release, err := reserveCheckpointDisk(t.TempDir(), 101, 0)
	if err == nil {
		release()
		t.Fatal("oversized materialization admitted")
	}
	root := t.TempDir()
	release, err = reserveCheckpointDisk(root, 60, 0)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := reserveCheckpointDisk(root, 60, 0); err == nil {
		second()
		t.Fatal("concurrent copies spent the same free capacity")
	}
	release()
	release()
	third, err := reserveCheckpointDisk(root, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	third()
	checkpointFreeBytes = func(string) (int64, error) { return 0, errors.New("statfs failed") }
	if r, err := reserveCheckpointDisk(root, 1, 0); err == nil {
		r()
		t.Fatal("unknown host capacity admitted")
	}
}
