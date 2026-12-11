package fedvoice

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const discoveryName = "fedvoice.local."

// lookupMDNS asks for a unicast answer to an mDNS query. This works on clients
// whose ordinary DNS resolver does not handle .local names.
func lookupMDNS(ctx context.Context) ([]netip.Addr, error) {
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(1400 * time.Millisecond))
	name := dnsmessage.MustNewName(discoveryName)
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: 1}, Questions: []dnsmessage.Question{
		{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET},
	}}
	packet, err := query.Pack()
	if err != nil {
		return nil, err
	}
	group := net.UDPAddrFromAddrPort(netip.MustParseAddrPort("224.0.0.251:5353"))
	if _, err := conn.WriteToUDP(packet, group); err != nil {
		return nil, err
	}
	buffer := make([]byte, 1500)
	for {
		n, sender, err := conn.ReadFromUDPAddrPort(buffer)
		if err != nil {
			return nil, err
		}
		if sender.Port() != 5353 {
			continue
		}
		if ips := mdnsVoiceAddresses(buffer[:n]); len(ips) != 0 {
			return ips, nil
		}
	}
}

func mdnsVoiceAddresses(packet []byte) []netip.Addr {
	var reply dnsmessage.Message
	if err := reply.Unpack(packet); err != nil || !reply.Response || reply.ID != 1 {
		return nil
	}
	var ips []netip.Addr
	for _, answer := range reply.Answers {
		if !strings.EqualFold(answer.Header.Name.String(), discoveryName) ||
			answer.Header.Class&0x7fff != dnsmessage.ClassINET || answer.Header.TTL == 0 {
			continue
		}
		a, ok := answer.Body.(*dnsmessage.AResource)
		if ok {
			ip := netip.AddrFrom4(a.A)
			if privateIP(ip) && !ip.IsLoopback() {
				ips = append(ips, ip)
			}
		}
	}
	return ips
}

func lookupVoiceLAN(ctx context.Context, network, host string) ([]netip.Addr, error) {
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	if name != "fedvoice" && name != "fedvoice.local" {
		return net.DefaultResolver.LookupNetIP(ctx, network, host)
	}
	check, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	ips, err := net.DefaultResolver.LookupNetIP(check, network, host)
	cancel()
	if err == nil || name == "fedvoice" {
		return ips, err
	}
	ips, discoverErr := lookupMDNS(ctx)
	if discoverErr != nil {
		return nil, errors.Join(err, discoverErr)
	}
	return ips, nil
}
