package firecracker

import (
	"errors"
	"path/filepath"
	"sync"
)

var checkpointDiskReservations = struct {
	sync.Mutex
	bytes map[string]int64
}{bytes: map[string]int64{}}
var checkpointFreeBytes = availableBytes

// Reserve worst-case materialization space, including non-reflink fallback.
// Existing disk consumption remains in statfs after release. Pending copies
// on this runner cannot all spend the same free bytes concurrently.
func reserveCheckpointDisk(root string, bytes, minFreeMB int64) (func(), error) {
	if bytes <= 0 || bytes > 2<<40 {
		return nil, errors.New("invalid checkpoint disk reservation")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	checkpointDiskReservations.Lock()
	defer checkpointDiskReservations.Unlock()
	available, err := checkpointFreeBytes(root)
	if err != nil {
		return nil, err
	}
	needed := bytes + max(0, minFreeMB)*(1<<20) + checkpointDiskReservations.bytes[root]
	if available < needed {
		return nil, &ErrInsufficientDiskHeadroom{Path: root, AvailableMB: available / (1 << 20), RequiredMB: (needed + (1 << 20) - 1) / (1 << 20)}
	}
	checkpointDiskReservations.bytes[root] += bytes
	var once sync.Once
	return func() {
		once.Do(func() {
			checkpointDiskReservations.Lock()
			defer checkpointDiskReservations.Unlock()
			checkpointDiskReservations.bytes[root] -= bytes
			if checkpointDiskReservations.bytes[root] == 0 {
				delete(checkpointDiskReservations.bytes, root)
			}
		})
	}, nil
}
