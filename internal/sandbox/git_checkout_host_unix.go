//go:build unix

package sandbox

import (
	"io/fs"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const hostGitCheckoutSupported = true

func startHostGitCheckout(cmd *exec.Cmd) error {
	// Leave Bash job control off so the shell and Git share one process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = time.Second
	return cmd.Start()
}

func hostGitAllocatedBytes(info fs.FileInfo) int64 {
	return int64(info.Sys().(*syscall.Stat_t).Blocks) * 512
}
