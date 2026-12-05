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
