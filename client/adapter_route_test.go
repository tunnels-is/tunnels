package client

import "testing"

// TestIPv4HostOnLink ...
func TestIPv4HostOnLink(t *testing.T) {
	if !ipv4HostOnLink("127.0.0.1/32") {
		t.Fatal("loopback /32 should be on-link")
	}
	if !ipv4HostOnLink("127.0.0.1") {
		t.Fatal("loopback host should be on-link")
	}
	if ipv4HostOnLink("0.0.0.0/0") {
		t.Fatal("default route is not an on-link host")
	}
	if ipv4HostOnLink("default") {
		t.Fatal("default keyword is not on-link")
	}
	if ipv4HostOnLink("1.2.3.4/32") {
		t.Fatal("public address should not be treated as on-link")
	}
	if ipv4HostOnLink("172.16.0.0/12") {
		t.Fatal("a tunnel prefix must not be skipped because its network address is on-link")
	}
}

func TestAllowHostIP(t *testing.T) {
	if got := allowHostIP("172.16.0.8"); got != "172.16.0.8" {
		t.Fatalf("host = %q", got)
	}
	if got := allowHostIP("172.16.0.8:22"); got != "172.16.0.8" {
		t.Fatalf("host:port = %q", got)
	}
	if allowHostIP("*:22") != "" || allowHostIP("") != "" || allowHostIP("not-an-ip") != "" {
		t.Fatal("non-host allow entries must not produce a route")
	}
}
