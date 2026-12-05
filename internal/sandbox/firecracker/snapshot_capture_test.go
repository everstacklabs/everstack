package firecracker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
)

type captureStore struct {
	snapshot.Disabled
	data      map[snapshot.Kind]string
	fail      bool
	published bool
}

func (s *captureStore) PutStream(_ context.Context, _, _ string, kind snapshot.Kind, _ string, r io.Reader) (snapshot.StreamRecord, error) {
	if s.fail {
		return snapshot.StreamRecord{}, errors.New("injected upload failure")
	}
	b, err := io.ReadAll(r)
	s.data[kind] = string(b)
	return snapshot.StreamRecord{Kind: kind, SizeBytes: int64(len(b))}, err
}
func (s *captureStore) PutManifest(context.Context, snapshot.Manifest) error {
	s.published = true
	return nil
}

func captureVM(t *testing.T, onSnapshot ...func(*MicroVM)) (*MicroVM, *atomic.Int32) {
	t.Helper()
	// Short socket path also works with macOS's 104 byte unix path limit.
	dir, err := os.MkdirTemp("", "fc-capture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	vm := &MicroVM{ID: "sandbox", Config: sandbox.InstanceConfig{TenantID: "tenant"}, workDir: dir, SocketPath: filepath.Join(dir, "api.sock"), RootfsPath: filepath.Join(dir, "rootfs.ext4")}
	if err := os.WriteFile(vm.RootfsPath, []byte("captured disk"), 0600); err != nil {
		t.Fatal(err)
	}
	resumes := &atomic.Int32{}
	listener, err := net.Listen("unix", vm.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/vm":
			if body["state"] == "Resumed" {
				resumes.Add(1)
				if err := os.WriteFile(vm.RootfsPath, []byte("new live disk"), 0600); err != nil {
					t.Error(err)
				}
			}
		case "/snapshot/create":
			for _, hook := range onSnapshot {
				hook(vm)
			}
			for _, field := range []string{"snapshot_path", "mem_file_path"} {
				if err := os.WriteFile(body[field], []byte("paused state"), 0600); err != nil {
					t.Error(err)
					w.WriteHeader(500)
					return
				}
			}
		default:
			t.Errorf("unexpected API %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return vm, resumes
}

func TestSaveSnapshotFreezesDiskBeforeResume(t *testing.T) {
	vm, resumes := captureVM(t)
	s := &captureStore{data: map[snapshot.Kind]string{}}
	if _, err := SaveSnapshot(context.Background(), vm, "tenant", "", s, TriggerSleep); err != nil {
		t.Fatal(err)
	}
	if resumes.Load() != 1 || !s.published {
		t.Fatalf("resumes=%d published=%v", resumes.Load(), s.published)
	}
	if got := s.data[snapshot.KindRootfs]; got != "captured disk" {
		t.Fatalf("snapshot contains live writes after resume: %q", got)
	}
	live, _ := os.ReadFile(vm.RootfsPath)
	if string(live) != "new live disk" {
		t.Fatal("parent disk was replaced")
	}
	stages, _ := filepath.Glob(filepath.Join(vm.workDir, "capture-*"))
	if len(stages) != 0 {
		t.Fatalf("capture staging leaked: %v", stages)
	}
}

func TestSaveSnapshotFailureResumesAndCleansStage(t *testing.T) {
	for _, diskFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "upload", true: "disk"}[diskFailure], func(t *testing.T) {
			vm, resumes := captureVM(t, func(vm *MicroVM) {
				if diskFailure {
					os.Remove(vm.RootfsPath)
				}
			})
			s := &captureStore{fail: true}
			if _, err := SaveSnapshot(context.Background(), vm, "tenant", "", s, TriggerSleep); err == nil {
				t.Fatal("accepted failed capture")
			}
			if resumes.Load() != 1 || s.published {
				t.Fatalf("resumes=%d published=%v", resumes.Load(), s.published)
			}
			stages, _ := filepath.Glob(filepath.Join(vm.workDir, "capture-*"))
			if len(stages) != 0 {
				t.Fatal("failed capture staging leaked")
			}
		})
	}
}

func TestSaveSnapshotRejectsForeignTenantBeforeCapture(t *testing.T) {
	vm, resumes := captureVM(t)
	if _, err := SaveSnapshot(context.Background(), vm, "victim", "", &captureStore{data: map[snapshot.Kind]string{}}, TriggerSleep); err == nil {
		t.Fatal("accepted foreign tenant")
	}
	if resumes.Load() != 0 {
		t.Fatal("touched foreign VM")
	}
}
