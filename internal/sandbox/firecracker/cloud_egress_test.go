package firecracker

import (
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/egress"
)

// Run in a disposable Linux network namespace with nft and CAP_NET_ADMIN.
func TestCloudEgressKernel(t *testing.T) {
	if os.Getenv("EVS_TEST_CLOUD_NFT") != "1" {
		t.Skip("requires isolated network namespace")
	}
	id := "cloud-qualification"
	cfg := NetworkConfig{HostIP: "10.0.19.1", TapDevice: tapNameForVM(id), Mode: sandbox.NetworkCloudRestricted}
	table := cloudTable(cfg.TapDevice)
	t.Cleanup(func() { exec.Command("nft", "delete", "table", "inet", table).Run() })
	dump := func() string {
		out, err := exec.Command("nft", "list", "table", "inet", table).CombinedOutput()
		if err != nil {
			t.Fatalf("read policy: %v: %s", err, out)
		}
		return string(out)
	}
	if err := installCloudEgress(&cfg); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"tcp dport 25", "@destinations", "limit rate over 100/second", "drop"} {
		if !strings.Contains(dump(), rule) {
			t.Fatalf("missing %s in installed policy", rule)
		}
	}
	grant := cloudDNSGrants(id)
	addr := netip.MustParseAddr("192.0.2.8")
	for i := 0; i < 2; i++ {
		if err := grant([]egress.AddressGrant{{Address: addr, TTL: 600}}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(dump(), addr.String()) {
		t.Fatal("resolved address missing")
	}
	if err := installCloudEgress(&cfg); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump(), addr.String()) {
		t.Fatal("reinstallation retained an earlier grant")
	}
	cfg.Mode = sandbox.NetworkCloudInternet
	if err := installCloudEgress(&cfg); err != nil {
		t.Fatal(err)
	}
	if rules := dump(); strings.Contains(rules, "@destinations") || !strings.Contains(rules, "tcp dport 25") {
		t.Fatal(rules)
	}
}

// The guest namespace reaches two controlled addresses hosted on the far side
// of the veth. A successful baseline distinguishes policy drops from bad routes.
func TestCloudEgressTraffic(t *testing.T) {
	if os.Getenv("EVS_TEST_CLOUD_PACKETS") != "1" {
		t.Skip("requires disposable Linux network namespace and CAP_NET_ADMIN")
	}
	id := "cloud-test-packets"
	tap := tapNameForVM(id)
	const guest = "evs-guest-fixture"
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("ip %v: %v %s", args, err, out)
		}
	}
	run("netns", "add", guest)
	t.Cleanup(func() { exec.Command("ip", "netns", "del", guest).Run() })
	run("link", "add", tap, "type", "veth", "peer", "name", "peer0", "netns", guest)
	t.Cleanup(func() { exec.Command("ip", "link", "del", tap).Run() })
	run("addr", "add", "10.0.19.1/30", "dev", tap)
	run("link", "set", tap, "up")
	run("-n", guest, "addr", "add", "10.0.19.2/30", "dev", "peer0")
	run("-n", guest, "link", "set", "peer0", "up")
	run("-n", guest, "route", "add", "default", "via", "10.0.19.1")
	const allowed = "192.0.2.8"
	const other = "192.0.2.9"
	for _, ip := range []string{allowed, other} {
		run("addr", "add", ip+"/32", "dev", tap)
	}
	ping := func(ip string, want bool) {
		t.Helper()
		out, err := exec.Command("ip", "netns", "exec", guest, "ping", "-c", "1", "-W", "1", ip).CombinedOutput()
		if (err == nil) != want {
			t.Fatalf("ping %s: %v %s (want success %t)", ip, err, out, want)
		}
	}
	// Open two local listeners before checking the SMTP rule. Neither delivers mail.
	for _, port := range []string{"25", "587"} {
		server, err := net.Listen("tcp4", net.JoinHostPort(allowed, port))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { server.Close() })
	}
	probeTCP := func(port string, want bool) {
		t.Helper()
		output, err := exec.Command("ip", "netns", "exec", guest, "nc", "-z", "-w", "1", allowed, port).CombinedOutput()
		if (err == nil) != want {
			t.Fatalf("TCP port %s: %v %s (want success %t)", port, err, output, want)
		}
	}
	probeTCP("25", true)
	cfg := NetworkConfig{TapDevice: tap, HostIP: "10.0.19.1", Mode: sandbox.NetworkCloudRestricted}
	table := cloudTable(tap)
	t.Cleanup(func() { exec.Command("nft", "delete", "table", "inet", table).Run() })
	if err := installCloudEgress(&cfg); err != nil {
		t.Fatal(err)
	}
	ping(allowed, false)
	if err := cloudDNSGrants(id)([]egress.AddressGrant{{Address: netip.MustParseAddr(allowed), TTL: 300}}); err != nil {
		t.Fatal(err)
	}
	ping(allowed, true)
	probeTCP("25", false)
	probeTCP("587", true)
	ping(other, false)
	cfg.Mode = sandbox.NetworkCloudInternet
	if err := installCloudEgress(&cfg); err != nil {
		t.Fatal(err)
	}
	ping(other, true)
	probeTCP("25", false)
	probeTCP("587", true)
}
