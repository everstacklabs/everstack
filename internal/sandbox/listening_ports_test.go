package sandbox

import "testing"

func TestParseListeningSocketsDropsResolverStub(t *testing.T) {
	out := `State  Recv-Q Send-Q Local Address:Port Peer Address:PortProcess
LISTEN 0      5            0.0.0.0:8000      0.0.0.0:*    users:(("python3",pid=325,fd=3))
LISTEN 0      4096   127.0.0.53%lo:53        0.0.0.0:*    users:(("systemd-resolve",pid=268,fd=14))
LISTEN 0      4096      127.0.0.54:53        0.0.0.0:*    users:(("systemd-resolve",pid=268,fd=16))
LISTEN 0      511        127.0.0.1:5173      0.0.0.0:*    users:(("node",pid=400,fd=20))
`
	ports := ParseListeningSockets(out)
	got := map[int]string{}
	for _, p := range ports {
		got[p.Port] = p.Address
	}
	if _, ok := got[53]; ok {
		t.Fatalf("resolver stub on :53 should be dropped, got %v", ports)
	}
	if got[8000] != "0.0.0.0" || got[5173] != "127.0.0.1" {
		t.Fatalf("user listeners must be kept with their address, got %v", ports)
	}
}

func TestStalePortFailurePreservesReplacementSession(t *testing.T) {
	replacement := &Instance{ID: "new"}
	mgr := &SandboxManager{instances: map[string]*Instance{"session": replacement}, instancesBySandbox: map[string]*Instance{"new": replacement, "old": {ID: "old"}}}
	mgr.purgeStaleSandbox("session", "old")
	if current, ok := mgr.GetInstance("session"); !ok || current != replacement || mgr.instancesBySandbox["old"] != nil {
		t.Fatal("stale guest cleanup lost the current session or retained the old guest")
	}
	mgr.purgeStaleSandbox("session", "new")
	if _, ok := mgr.GetInstance("session"); ok {
		t.Fatal("stale session was not purged")
	}
}
