package main

import (
	"context"
	"strings"
	"sync"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

type fakeEnvBackend struct {
	mu        sync.Mutex
	created   []string
	destroyed []string
}

func newFakeEnvBackend() *fakeEnvBackend { return &fakeEnvBackend{} }

func (f *fakeEnvBackend) Create(_ context.Context, id string, _ sandbox.InstanceConfig) (*sandbox.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, id)
	return &sandbox.Instance{ID: id}, nil
}

func (f *fakeEnvBackend) Exec(_ context.Context, _ string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	stdout := ""
	for _, arg := range req.Command {
		if strings.Contains(arg, "wrapper.") {
			stdout = `{"__result__":"ok"}`
			break
		}
	}
	return &sandbox.ExecResult{ExitCode: 0, Stdout: stdout}, nil
}

func (f *fakeEnvBackend) WriteFile(context.Context, string, string, []byte) error { return nil }

func (f *fakeEnvBackend) Destroy(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyed = append(f.destroyed, id)
	return nil
}

func (f *fakeEnvBackend) List(context.Context) ([]*sandbox.Instance, error) { return nil, nil }

func (f *fakeEnvBackend) createdIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.created...)
}
