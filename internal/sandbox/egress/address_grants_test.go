package egress

import (
	"testing"

	"github.com/miekg/dns"
)

func TestAddressGrantsFollowOnlyTheRequestedName(t *testing.T) {
	msg := new(dns.Msg)
	msg.SetQuestion("registry.example.", dns.TypeA)
	msg.Response = true
	for _, line := range []string{"registry.example. 20 IN CNAME cdn.example.", "cdn.example. 30 IN A 192.0.2.9", "other.example. 40 IN A 192.0.2.10", "cdn.example. 50 IN A 10.0.0.3"} {
		rr, err := dns.NewRR(line)
		if err != nil {
			t.Fatal(err)
		}
		msg.Answer = append(msg.Answer, rr)
	}
	got := addressGrants(msg.Question[0], msg)
	if len(got) != 1 || got[0].Address.String() != "192.0.2.9" || got[0].TTL != 30 {
		t.Fatal(got)
	}
	msg.Truncated = true
	if len(addressGrants(msg.Question[0], msg)) != 0 {
		t.Fatal("granted partial answer")
	}
}
