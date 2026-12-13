package docker

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

var _ sandbox.Snapshotter = (*DockerBackend)(nil)

// Docker's copy API can return only the mount point for a tmpfs. Read
// from the guest's mount namespace and keep the workspace/ prefix used
// by existing saves. Never extract guest-controlled names on the host.
func (b *DockerBackend) Snapshot(ctx context.Context, id, src, dest string) error {
	if src != sandbox.DefaultWorkDir {
		return errors.New("docker snapshot requires the workspace root")
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".workspace-*.partial")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	w := &workspaceWriter{w: f, remaining: sandbox.WorkspaceSnapshotTransportMaxBytes}
	if err = b.archiveExec(ctx, id, []string{"tar", "-czf", "-", "-C", "/", "workspace"}, nil, w); err != nil {
		return fmt.Errorf("capture workspace: %w", err)
	}
	// Docker's multiplexed reader can return clean EOF on a dropped
	// connection. A successful exec alone does not prove the gzip arrived.
	if err = checkArchive(ctx, f); err != nil {
		return fmt.Errorf("incomplete workspace capture: %w", err)
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), dest)
}

type workspaceWriter struct {
	w         io.Writer
	remaining int64
}

func (w *workspaceWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, sandbox.NewWorkspaceTooLarge(sandbox.WorkspaceSnapshotTransportMaxBytes+1, sandbox.WorkspaceSnapshotTransportMaxBytes)
	}
	n, err := w.w.Write(p)
	w.remaining -= int64(n)
	return n, err
}

func checkArchive(ctx context.Context, f *os.File) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	r, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer r.Close()
	buf := make([]byte, 64<<10)
	var total int64
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(buf)
		total += int64(n)
		if err == io.EOF {
			if total < 3*512 || total%512 != 0 {
				return errors.New("invalid tar stream length")
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (b *DockerBackend) Restore(ctx context.Context, id, src, dest string) error {
	if dest != sandbox.DefaultWorkDir {
		return errors.New("docker restore requires the workspace root")
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return b.archiveExec(ctx, id, []string{"tar", "-xzf", "-", "--strip-components=1", "-C", dest, "--no-same-owner", "--no-same-permissions"}, f, io.Discard)
}

// Stream over the configured daemon connection, including on remote
// engines. Do not put archive bytes, paths or stderr into sandbox logs.
func (b *DockerBackend) archiveExec(ctx context.Context, id string, cmd []string, in *os.File, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	proc, err := b.client.ContainerExecCreate(ctx, id, container.ExecOptions{
		Cmd: cmd, AttachStdout: true, AttachStderr: true, AttachStdin: in != nil, WorkingDir: "/",
	})
	if err != nil {
		return err
	}
	conn, err := b.client.ContainerExecAttach(ctx, proc.ID, container.ExecAttachOptions{})
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, conn.Close)
	defer stop()
	var sent chan error
	if in != nil {
		sent = make(chan error, 1)
		go func() {
			_, err := io.Copy(conn.Conn, in)
			if closeErr := conn.CloseWrite(); err == nil {
				err = closeErr
			}
			if err != nil {
				conn.Close()
			}
			sent <- err
		}()
	}
	_, err = stdcopy.StdCopy(out, io.Discard, conn.Reader)
	if sent != nil {
		if err != nil {
			conn.Close()
		}
		if writeErr := <-sent; err == nil {
			err = writeErr
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	// The daemon can flush the last frame just before publishing the exit code.
	for {
		state, err := b.client.ContainerExecInspect(ctx, proc.ID)
		if err != nil {
			return err
		}
		if !state.Running {
			if state.ExitCode != 0 {
				return fmt.Errorf("workspace tar exited %d", state.ExitCode)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
