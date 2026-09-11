package sandbox

import (
	"context"
	"testing"
)

func TestBindOpenAIExecutorOwnershipRejectsForeignInstance(t *testing.T) {
	inst := &Instance{ID: "sbx_openai_a", InstanceID: "instance-a", Config: InstanceConfig{TenantID: "tenant-a", SessionID: "openai_a"}}
	m := &SandboxManager{
		instances:          map[string]*Instance{"openai_a": inst},
		instancesBySandbox: map[string]*Instance{"sbx_openai_a": inst},
	}
	if _, err := m.BindOpenAIExecutorOwnership(context.Background(), inst.ID, "tenant-a", "instance-b"); err == nil {
		t.Fatal("foreign instance rebound sandbox")
	}
	if _, err := m.LookupOpenAIExecutorSandbox(context.Background(), inst.ID, "tenant-a", "instance-b"); err == nil {
		t.Fatal("foreign instance looked up sandbox")
	}
}

func TestBindOpenAIExecutorOwnershipBindsUnscopedSandbox(t *testing.T) {
	inst := &Instance{ID: "sbx_openai_a", Config: InstanceConfig{TenantID: "tenant-a", SessionID: "openai_a"}}
	m := &SandboxManager{
		instances:          map[string]*Instance{"openai_a": inst},
		instancesBySandbox: map[string]*Instance{"sbx_openai_a": inst},
	}
	got, err := m.BindOpenAIExecutorOwnership(context.Background(), inst.ID, "tenant-a", "instance-a")
	if err != nil {
		t.Fatal(err)
	}
	if got.InstanceID != "instance-a" || inst.InstanceID != "instance-a" {
		t.Fatalf("instance binding = %q", got.InstanceID)
	}
}

func TestBindOpenAIExecutorOwnershipRejectsArbitrarySandbox(t *testing.T) {
	inst := &Instance{ID: "sbx_regular", Config: InstanceConfig{TenantID: "tenant-a", SessionID: "regular"}}
	m := &SandboxManager{
		instances:          map[string]*Instance{"regular": inst},
		instancesBySandbox: map[string]*Instance{"sbx_regular": inst},
	}
	if _, err := m.BindOpenAIExecutorOwnership(context.Background(), inst.ID, "tenant-a", "instance-a"); err == nil {
		t.Fatal("arbitrary tenant sandbox was reassociated as an OpenAI executor")
	}
}
