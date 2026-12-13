//go:build !unix

package sandbox

import (
	"io/fs"
	"os/exec"
)

const hostGitCheckoutSupported = false

func startHostGitCheckout(*exec.Cmd) error {
	return ErrHostGitCheckoutUnsupported
}

func hostGitAllocatedBytes(info fs.FileInfo) int64 {
	return info.Size()
}
