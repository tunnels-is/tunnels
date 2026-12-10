package wgserver

import (
	"net/netip"
	"sync"
	"testing"
)

func mustAddr(t *testing.T, s string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func hostRules(t *testing.T, ips ...string) []aclEntry {
	t.Helper()
	e := make([]aclEntry, 0, len(ips))
	for _, ip := range ips {
		e = append(e, aclEntry{addr: mustAddr(t, ip)})
	}
	return e
}

func setupFW(t *testing.T, subnet4, subnet6 string) {
	t.Helper()
	if err := initFirewall(subnet4, subnet6); err != nil {
		t.Fatal(err)
	}
}

func entry(t *testing.T, ip string) *fwPeer {
	t.Helper()
	p, ok := fwClassify(mustAddr(t, ip))
	if !ok || p == nil {
		t.Fatalf("no peer entry for %s", ip)
	}
	return p
}

func flowLen(p *fwPeer) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.flows)
}

// TestInitFirewall_RejectsLargeSubnet ...
func TestInitFirewall_RejectsLargeSubnet(t *testing.T) {
	if err := initFirewall("10.0.0.0/8", ""); err == nil {
		t.Fatal("subnet larger than /12 must be rejected")
	}
	if err := initFirewall("172.16.0.0/11", ""); err == nil {
		t.Fatal("subnet larger than /12 must be rejected")
	}
	if err := initFirewall("172.16.0.0/12", ""); err != nil {
		t.Fatalf("/12 should be accepted: %v", err)
	}
	if err := initFirewall("10.0.0.0/24", ""); err != nil {
		t.Fatalf("/24 should be accepted: %v", err)
	}
}

// TestV4Offset ...
func TestV4Offset(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	for _, tc := range []struct {
		ip   string
		want uint32
		ok   bool
	}{
		{"10.0.0.0", 0, true},
		{"10.0.0.1", 1, true},
		{"10.0.0.255", 255, true},
		{"10.0.1.0", 0, false},
		{"8.8.8.8", 0, false},
	} {
		off, ok := v4Offset(mustAddr(t, tc.ip))
		if ok != tc.ok || (ok && off != tc.want) {
			t.Fatalf("%s: got (%d,%v) want (%d,%v)", tc.ip, off, ok, tc.want, tc.ok)
		}
	}
}

// TestResetPeer_DefaultDeny ...
func TestResetPeer_DefaultDeny(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p := entry(t, "10.0.0.5")
	if p.allowedContains(mustAddr(t, "10.0.0.10"), 80) {
		t.Fatal("fresh peer must allow nobody")
	}
}

// TestSetAllowed_ReplaceAndClear ...
func TestSetAllowed_ReplaceAndClear(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p := entry(t, "10.0.0.5")

	p.setAllowed(hostRules(t, "10.0.0.10"), false)
	if !p.allowedContains(mustAddr(t, "10.0.0.10"), 80) {
		t.Fatal("allowed src should be present")
	}

	p.setAllowed(hostRules(t, "10.0.0.11"), false)
	if p.allowedContains(mustAddr(t, "10.0.0.10"), 80) {
		t.Fatal("replace-set must drop the old entry")
	}
	if !p.allowedContains(mustAddr(t, "10.0.0.11"), 80) {
		t.Fatal("replace-set must contain the new entry")
	}

	p.setAllowed(nil, false)
	if p.allowedContains(mustAddr(t, "10.0.0.11"), 80) {
		t.Fatal("empty list must clear the allowlist")
	}
}

// TestSetAllowed_AllowAll ...
func TestSetAllowed_AllowAll(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p := entry(t, "10.0.0.5")

	p.setAllowed(nil, true)
	if !p.allowedContains(mustAddr(t, "10.0.0.99"), 80) {
		t.Fatal("allow-all must permit any source")
	}
	if !p.allowedContains(mustAddr(t, "10.88.0.1"), 80) {
		t.Fatal("allow-all must permit a cross-server source too")
	}

	p.setAllowed(hostRules(t, "10.0.0.10"), false)
	if p.allowedContains(mustAddr(t, "10.0.0.99"), 80) {
		t.Fatal("clearing allow-all must revert to the explicit list")
	}
	if !p.allowedContains(mustAddr(t, "10.0.0.10"), 80) {
		t.Fatal("explicit entry should remain after allow-all is cleared")
	}
}

// TestResetPeer_AllowAllDefaultsOff ...
func TestResetPeer_AllowAllDefaultsOff(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	if entry(t, "10.0.0.5").allowedContains(mustAddr(t, "10.0.0.99"), 80) {
		t.Fatal("a fresh peer must not allow-all by default")
	}
}

// TestFlow_TouchAndMatch ...
func TestFlow_TouchAndMatch(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p := entry(t, "10.0.0.5")

	k := flowKey{remote: mustAddr(t, "10.0.0.10"), rport: 22, lport: 1000, proto: 6}
	if p.flowMatch(k) {
		t.Fatal("untracked flow must not match")
	}
	p.touchFlow(k)
	if !p.flowMatch(k) {
		t.Fatal("tracked flow must match")
	}
	other := flowKey{remote: mustAddr(t, "10.0.0.10"), rport: 23, lport: 1000, proto: 6}
	if p.flowMatch(other) {
		t.Fatal("a different flow key must not match")
	}
}

// TestCleanFlows_AgesIdleKeepsActive ...
func TestCleanFlows_AgesIdleKeepsActive(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p := entry(t, "10.0.0.5")

	idle := flowKey{remote: mustAddr(t, "10.0.0.10"), rport: 1, lport: 1, proto: 6}
	active := flowKey{remote: mustAddr(t, "10.0.0.11"), rport: 2, lport: 2, proto: 6}
	p.touchFlow(idle)
	p.touchFlow(active)

	cleanFlows()
	if flowLen(p) != 2 {
		t.Fatalf("after first clean want 2 flows, got %d", flowLen(p))
	}

	p.touchFlow(active)
	cleanFlows()
	if flowLen(p) != 1 {
		t.Fatalf("after second clean want 1 flow, got %d", flowLen(p))
	}
	if !p.flowMatch(active) {
		t.Fatal("active flow must survive")
	}
}

// TestResetPeer_WipesPriorState ...
func TestResetPeer_WipesPriorState(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p1 := entry(t, "10.0.0.5")
	p1.setAllowed(hostRules(t, "10.0.0.10"), false)
	p1.touchFlow(flowKey{remote: mustAddr(t, "10.0.0.11"), rport: 1, lport: 1, proto: 6})

	resetPeer("10.0.0.5")
	p2 := entry(t, "10.0.0.5")
	if p2 == p1 {
		t.Fatal("reset must install a fresh entry")
	}
	if p2.allowedContains(mustAddr(t, "10.0.0.10"), 80) {
		t.Fatal("reset must wipe the allowlist")
	}
	if flowLen(p2) != 0 {
		t.Fatal("reset must wipe tracked flows")
	}
}

// TestDualStack_SharesEntry ...
func TestDualStack_SharesEntry(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "fd00::/64")
	resetPeer("10.0.0.5", "fd00::5")
	p4, _ := fwClassify(mustAddr(t, "10.0.0.5"))
	p6, _ := fwClassify(mustAddr(t, "fd00::5"))
	if p4 == nil || p4 != p6 {
		t.Fatal("v4 and v6 addresses of one device must share a peer entry")
	}
}

// TestV6Map_CleanupOnReuse ...
func TestV6Map_CleanupOnReuse(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "fd00::/64")
	resetPeer("10.0.0.5", "fd00::aaaa")
	resetPeer("10.0.0.5", "fd00::bbbb")

	if p, _ := fwClassify(mustAddr(t, "fd00::aaaa")); p != nil {
		t.Fatal("old device's v6 map entry must be reclaimed on v4 reuse")
	}
	if p, _ := fwClassify(mustAddr(t, "fd00::bbbb")); p == nil {
		t.Fatal("new device's v6 entry must be present")
	}
}

// TestFirewallSnapshot ...
func TestFirewallSnapshot(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	entry(t, "10.0.0.5").setAllowed(hostRules(t, "10.0.0.10", "10.0.0.11"), false)
	resetPeer("10.0.0.6")

	snap := firewallSnapshot()
	if len(snap) != 1 {
		t.Fatalf("want 1 peer with a policy, got %d", len(snap))
	}
	if len(snap[mustAddr(t, "10.0.0.5")]) != 2 {
		t.Fatalf("want 2 allowed srcs, got %d", len(snap[mustAddr(t, "10.0.0.5")]))
	}
}

// TestParseACLEntry ...
func TestParseACLEntry(t *testing.T) {
	for _, tc := range []struct {
		in      string
		ok      bool
		addr    string
		port    uint16
		anyHost bool
	}{
		{"10.0.0.5", true, "10.0.0.5", 0, false},
		{"10.0.0.5:22", true, "10.0.0.5", 22, false},
		{"*:443", true, "", 443, true},
		{"fd00::5", true, "fd00::5", 0, false},
		{"[fd00::5]:22", true, "fd00::5", 22, false},
		{"", false, "", 0, false},
		{"10.0.0.5:0", false, "", 0, false},
		{"*:0", false, "", 0, false},
		{"*:bad", false, "", 0, false},
		{"10.0.0.5:99999", false, "", 0, false},
		{"not-an-ip", false, "", 0, false},
	} {
		e, ok := parseACLEntry(tc.in)
		if ok != tc.ok {
			t.Fatalf("%q: ok=%v want %v", tc.in, ok, tc.ok)
		}
		if !ok {
			continue
		}
		if e.anyHost != tc.anyHost || e.port != tc.port {
			t.Fatalf("%q: got anyHost=%v port=%d", tc.in, e.anyHost, e.port)
		}
		if !tc.anyHost && e.addr != mustAddr(t, tc.addr) {
			t.Fatalf("%q: got addr=%v want %v", tc.in, e.addr, tc.addr)
		}
	}
}

// TestSetAllowed_PortRules ...
func TestSetAllowed_PortRules(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p := entry(t, "10.0.0.5")

	p.setAllowed([]aclEntry{
		{addr: mustAddr(t, "10.0.0.10"), port: 22},
		{anyHost: true, port: 443},
		{addr: mustAddr(t, "10.0.0.11")},
	}, false)

	if !p.allowedContains(mustAddr(t, "10.0.0.10"), 22) {
		t.Fatal("host:port must allow its port")
	}
	if p.allowedContains(mustAddr(t, "10.0.0.10"), 80) {
		t.Fatal("host:port must deny other ports")
	}

	if !p.allowedContains(mustAddr(t, "10.0.0.99"), 443) {
		t.Fatal("*:port must allow any source on that port")
	}
	if p.allowedContains(mustAddr(t, "10.0.0.99"), 22) {
		t.Fatal("*:port must not allow other ports")
	}

	if !p.allowedContains(mustAddr(t, "10.0.0.11"), 1) || !p.allowedContains(mustAddr(t, "10.0.0.11"), 65000) {
		t.Fatal("bare host must allow all ports")
	}
}

// TestSetAllowed_BareHostSupersedesPort ...
func TestSetAllowed_BareHostSupersedesPort(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p := entry(t, "10.0.0.5")

	p.setAllowed([]aclEntry{
		{addr: mustAddr(t, "10.0.0.10"), port: 22},
		{addr: mustAddr(t, "10.0.0.10")},
	}, false)
	if !p.allowedContains(mustAddr(t, "10.0.0.10"), 80) {
		t.Fatal("bare host must supersede a same-source IP:PORT entry")
	}
}

// TestL4Ports ...
func TestL4Ports(t *testing.T) {
	l4 := []byte{0x00, 0x16, 0x30, 0x39}
	for _, proto := range []byte{6, protoUDP} {
		sp, dp := l4Ports(proto, l4)
		if sp != 22 || dp != 12345 {
			t.Fatalf("proto %d: got %d/%d", proto, sp, dp)
		}
	}
	if sp, dp := l4Ports(1, l4); sp != 0 || dp != 0 {
		t.Fatalf("ICMP should report 0/0, got %d/%d", sp, dp)
	}
	if sp, dp := l4Ports(6, []byte{0x00}); sp != 0 || dp != 0 {
		t.Fatalf("short l4 should report 0/0, got %d/%d", sp, dp)
	}
}

// TestFwPeer_ConcurrentSafe ...
func TestFwPeer_ConcurrentSafe(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	resetPeer("10.0.0.5")
	p := entry(t, "10.0.0.5")

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			k := flowKey{remote: mustAddr(t, "10.0.0.10"), rport: uint16(n), lport: 1, proto: 6}
			for {
				select {
				case <-stop:
					return
				default:
					p.touchFlow(k)
					p.flowMatch(k)
					p.allowedContains(mustAddr(t, "10.0.0.20"), 80)
				}
			}
		}(i)
	}
	for i := 0; i < 200; i++ {
		p.setAllowed(hostRules(t, "10.0.0.20"), false)
		cleanFlows()
	}
	close(stop)
	wg.Wait()
}

// TestApplyPeerFirewallSlot_MovesOnIPChange ...
func TestApplyPeerFirewallSlot_MovesOnIPChange(t *testing.T) {
	setupFW(t, "10.0.0.0/24", "")
	applyPeerFirewallSlot("abc", "10.0.0.10", "")
	p, local := fwClassify(mustAddr(t, "10.0.0.10"))
	if !local || p == nil {
		t.Fatal("missing peer at old IP")
	}
	applyPeerFirewallSlot("abc", "10.0.0.20", "")
	if p, local := fwClassify(mustAddr(t, "10.0.0.10")); local && p != nil {
		t.Fatal("old IP slot must be dropped")
	}
	if p, local := fwClassify(mustAddr(t, "10.0.0.20")); !local || p == nil {
		t.Fatal("new IP must have a firewall slot")
	}
}
