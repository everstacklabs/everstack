package egress

import (
	"net/netip"
	"strings"

	"github.com/miekg/dns"
)

// AddressGrant binds one IPv4 address to a DNS answer for an approved host.
type AddressGrant struct {
	Address netip.Addr
	TTL     uint32
}

func addressGrants(q dns.Question, resp *dns.Msg) []AddressGrant {
	if !resp.Response || resp.Opcode != dns.OpcodeQuery || len(resp.Question) != 1 || !strings.EqualFold(resp.Question[0].Name, q.Name) || resp.Question[0].Qclass != q.Qclass || resp.Question[0].Qtype != q.Qtype {
		return nil
	}
	if q.Qclass != dns.ClassINET || q.Qtype != dns.TypeA || resp.Rcode != dns.RcodeSuccess || resp.Truncated {
		return nil
	}
	aliases := map[string]string{}
	for _, rr := range resp.Answer {
		if c, ok := rr.(*dns.CNAME); ok && c.Hdr.Class == dns.ClassINET {
			aliases[strings.ToLower(c.Hdr.Name)] = strings.ToLower(c.Target)
		}
	}
	name := strings.ToLower(q.Name)
	for hops := 0; aliases[name] != ""; hops++ {
		if hops >= 16 {
			return nil
		}
		name = aliases[name]
	}
	var grants []AddressGrant
	for _, rr := range resp.Answer {
		a, ok := rr.(*dns.A)
		if !ok || a.Hdr.Class != dns.ClassINET || !strings.EqualFold(a.Hdr.Name, name) {
			continue
		}
		ip, ok := netip.AddrFromSlice(a.A.To4())
		if ok && ip.IsGlobalUnicast() && !ip.IsPrivate() {
			grants = append(grants, AddressGrant{Address: ip, TTL: a.Hdr.Ttl})
		}
	}
	return grants
}
