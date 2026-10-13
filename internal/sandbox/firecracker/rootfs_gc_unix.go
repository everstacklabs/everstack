//go:build linux || darwin

package firecracker

import (
	"time"

	"golang.org/x/sys/unix"
)

// statFile follows symlinks, like the open-file scan does, so both sides
// of the in-use comparison name the same inode.
func statFile(path string) (fileMeta, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return fileMeta{}, err
	}
	return fileMeta{
		id:        fileID{dev: uint64(st.Dev), ino: st.Ino}, //nolint:gosec // dev is a device number, never negative
		ctime:     time.Unix(st.Ctim.Unix()),
		allocated: st.Blocks * 512,
	}, nil
}
