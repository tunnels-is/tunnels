package wgserver

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"

	"github.com/tunnels-is/tunnels/types"
	"github.com/vishvananda/netlink"
)

const tunnelsFwdChainPrefix = "TUNNELS_FWD"

func tunnelsFwdChainName(iface string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			return r
		default:
			return '_'
		}
	}, iface)
	if clean == "" {
		return tunnelsFwdChainPrefix
	}
	name := tunnelsFwdChainPrefix + "_" + clean
	if len(name) > 28 {
		return name[:28]
	}
	return name
}

func setupNet(cfg *Config) error {
	serverIP, prefixLen, err := assignWGAddresses(cfg)
	if err != nil {
		return err
	}

	flushWGRules(cfg)

	if err := allowWireGuardPort(cfg.WireGuardPort); err != nil {
		return fmt.Errorf("allow WireGuard INPUT port: %w", err)
	}

	if err := dropHostInput(cfg.WireGuardIface); err != nil {
		return fmt.Errorf("drop host INPUT from %s: %w", cfg.WireGuardIface, err)
	}

	if err := enableForwarding(cfg); err != nil {
		return fmt.Errorf("enable forwarding: %w", err)
	}

	if err := addForwardRules(cfg, cfg.WireGuardSubnet6 != ""); err != nil {
		return fmt.Errorf("add FORWARD rules: %w", err)
	}

	if err := addMasquerade(cfg.WireGuardSubnet, cfg.InternetIface); err != nil {
		return fmt.Errorf("add egress NAT: %w", err)
	}

	if cfg.WireGuardSubnet6 != "" {
		if err := addMasquerade6(cfg.WireGuardSubnet6, cfg.InternetIface); err != nil {
			return fmt.Errorf("add IPv6 MASQUERADE: %w", err)
		}
	} else {

		if err := addIPv6Drop(cfg.WireGuardIface); err != nil {
			return fmt.Errorf("add IPv6 DROP: %w", err)
		}
	}

	INFO("network setup complete, server IP=", serverIP.String(), "/", prefixLen)
	return nil
}

func assignWGAddresses(cfg *Config) (net.IP, int, error) {
	link, err := netlink.LinkByName(cfg.WireGuardIface)
	if err != nil {
		return nil, 0, fmt.Errorf("interface %q not found: %w", cfg.WireGuardIface, err)
	}

	_, ipNet, err := net.ParseCIDR(cfg.WireGuardSubnet)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid WireGuardSubnet %q: %w", cfg.WireGuardSubnet, err)
	}

	serverIP := firstHost(ipNet)
	addr := &netlink.Addr{
		IPNet: &net.IPNet{IP: serverIP, Mask: ipNet.Mask},
	}
	if err := netlink.AddrAdd(link, addr); err != nil {
		return nil, 0, fmt.Errorf("AddrAdd %s: %w", serverIP, err)
	}

	if cfg.WireGuardSubnet6 != "" {
		_, ipNet6, err := net.ParseCIDR(cfg.WireGuardSubnet6)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid WireGuardSubnet6 %q: %w", cfg.WireGuardSubnet6, err)
		}
		serverIPv6 := firstHost6(ipNet6)
		addr6 := &netlink.Addr{
			IPNet: &net.IPNet{IP: serverIPv6, Mask: ipNet6.Mask},
		}
		if err := netlink.AddrAdd(link, addr6); err != nil {
			return nil, 0, fmt.Errorf("AddrAdd IPv6 %s: %w", serverIPv6, err)
		}
		INFO("IPv6 address assigned: ", serverIPv6.String(), "/", maskBits(ipNet6.Mask))
	}

	if err := netlink.LinkSetUp(link); err != nil {
		return nil, 0, fmt.Errorf("LinkSetUp: %w", err)
	}
	return serverIP, maskBits(ipNet.Mask), nil
}

func cleanupNet(cfg *Config) {

	flushWGRules(cfg)
}

func flushWGRules(cfg *Config) {
	portStr := fmt.Sprintf("%d", cfg.WireGuardPort)
	wg := cfg.WireGuardIface
	internetIface := cfg.InternetIface

	for _, bin := range []string{"iptables", "ip6tables"} {
		drainInputRules(bin, portStr, wg)
		drainForwardRules(bin, wg, internetIface)
	}

	drainNATRules(cfg, internetIface)

	drainRule("ip6tables", "-D", "FORWARD", "-i", wg, "-j", "DROP")
	drainRule("ip6tables", "-D", "FORWARD", "-o", wg, "-j", "DROP")

	drainMeshRules(cfg)
}

func drainInputRules(bin, portStr, wg string) {
	drainRule(bin, "-D", "INPUT", "-p", "udp", "--dport", portStr, "-j", "ACCEPT")
	drainRule(bin, "-D", "INPUT", "-i", wg, "-j", "DROP")
}

func drainForwardRules(bin, wg, internetIface string) {
	chain := tunnelsFwdChainName(wg)
	drainRule(bin, "-D", "FORWARD", "-j", chain)
	_ = exec.Command(bin, "-F", chain).Run()
	_ = exec.Command(bin, "-X", chain).Run()
	drainRule(bin, "-D", "FORWARD", "-j", tunnelsFwdChainPrefix)
	_ = exec.Command(bin, "-F", tunnelsFwdChainPrefix).Run()
	_ = exec.Command(bin, "-X", tunnelsFwdChainPrefix).Run()

	drainRule(bin, "-D", "FORWARD", "-i", wg, "-o", wg, "-j", "ACCEPT")

	drainRule(bin, "-D", "FORWARD", "-i", wg, "-o", internetIface, "-j", "ACCEPT")

	drainRule(bin, "-D", "FORWARD",
		"-i", internetIface, "-o", wg,
		"-m", "state", "--state", "RELATED,ESTABLISHED",
		"-j", "ACCEPT")

	drainRule(bin, "-D", "FORWARD", "-i", internetIface, "-o", wg, "-j", "DROP")
}

func drainNATRules(cfg *Config, internetIface string) {
	if cfg.WireGuardSubnet != "" {
		drainRule("iptables", masqueradeArgs("-D", cfg.WireGuardSubnet, internetIface)...)
		if cfg.PublicIP != "" {
			drainRule("iptables", "-t", "nat", "-D", "POSTROUTING",
				"-s", cfg.WireGuardSubnet, "-o", internetIface, "-j", "SNAT", "--to-source", cfg.PublicIP)
		}
	}

	if cfg.WireGuardSubnet6 != "" {
		drainRule("ip6tables",
			"-t", "nat", "-D", "POSTROUTING",
			"-s", cfg.WireGuardSubnet6, "-o", internetIface, "-j", "MASQUERADE")
	}
}

func drainMeshRules(cfg *Config) {
	if cfg.WireGuardMeshPort <= 0 {
		return
	}
	meshPort := fmt.Sprintf("%d", cfg.WireGuardMeshPort)
	mesh := meshIface(cfg)
	wg := cfg.WireGuardIface
	for _, bin := range []string{"iptables", "ip6tables"} {
		drainRule(bin, "-D", "INPUT", "-p", "udp", "--dport", meshPort, "-j", "ACCEPT")
		drainRule(bin, "-D", "INPUT", "-i", mesh, "-j", "DROP")
	}
	drainRule("iptables", "-D", "FORWARD", "-i", mesh, "-o", wg, "-j", "ACCEPT")
	drainRule("iptables", "-D", "FORWARD", "-i", wg, "-o", mesh, "-j", "ACCEPT")
	drainRule("iptables", "-t", "mangle", "-D", "FORWARD", "-o", mesh,
		"-p", "tcp", "--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--clamp-mss-to-pmtu")
}

func addMeshRules(cfg *Config) error {
	if cfg.WireGuardMeshPort == 0 {
		return nil
	}
	mesh := meshIface(cfg)
	portStr := fmt.Sprintf("%d", cfg.WireGuardMeshPort)

	if err := execIPTables("-A", "INPUT", "-p", "udp", "--dport", portStr, "-j", "ACCEPT"); err != nil {
		return err
	}
	if err := execIP6Tables("-A", "INPUT", "-p", "udp", "--dport", portStr, "-j", "ACCEPT"); err != nil {
		return err
	}
	if err := dropHostInput(mesh); err != nil {
		return err
	}
	return execIPTables("-t", "mangle", "-A", "FORWARD", "-o", mesh,
		"-p", "tcp", "--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--clamp-mss-to-pmtu")
}

func drainRule(bin string, args ...string) {
	for {
		if err := exec.Command(bin, args...).Run(); err != nil {
			return
		}
	}
}

func allowWireGuardPort(port int) error {
	portStr := fmt.Sprintf("%d", port)
	if err := execIPTables("-A", "INPUT", "-p", "udp", "--dport", portStr, "-j", "ACCEPT"); err != nil {
		return err
	}
	return execIP6Tables("-A", "INPUT", "-p", "udp", "--dport", portStr, "-j", "ACCEPT")
}

func dropHostInput(iface string) error {
	if err := execIPTables("-I", "INPUT", "-i", iface, "-j", "DROP"); err != nil {
		return err
	}
	return execIP6Tables("-I", "INPUT", "-i", iface, "-j", "DROP")
}

func addForwardRules(cfg *Config, withIPv6 bool) error {
	wgIface := cfg.WireGuardIface
	netIface := cfg.InternetIface
	chain := tunnelsFwdChainName(wgIface)
	drop4, drop6, err := egressDropCIDRs(cfg)
	if err != nil {
		return fmt.Errorf("host egress prefixes: %w", err)
	}
	bins := []func(...string) error{execIPTables}
	if withIPv6 {
		bins = append(bins, execIP6Tables)
	}
	for i, bin := range bins {
		if err := ensureTunnelsFwdChain(bin, chain); err != nil {
			return err
		}
		if err := bin("-A", chain, "-i", wgIface, "-o", wgIface, "-j", "ACCEPT"); err != nil {
			return err
		}
		if err := bin(
			"-A", chain,
			"-i", netIface, "-o", wgIface,
			"-m", "state", "--state", "RELATED,ESTABLISHED",
			"-j", "ACCEPT",
		); err != nil {
			return err
		}
		if err := bin("-A", chain, "-i", netIface, "-o", wgIface, "-j", "DROP"); err != nil {
			return err
		}
		if cfg.WireGuardMeshPort > 0 {
			mesh := meshIface(cfg)
			if err := bin("-A", chain, "-i", mesh, "-o", wgIface, "-j", "ACCEPT"); err != nil {
				return err
			}
			if err := bin("-A", chain, "-i", wgIface, "-o", mesh, "-j", "ACCEPT"); err != nil {
				return err
			}
			if err := bin("-A", chain, "-i", mesh, "-j", "DROP"); err != nil {
				return err
			}
		}
		cidrs := drop4
		if i != 0 {
			cidrs = drop6
		}
		for _, d := range cidrs {
			if err := bin(destDropArgs(chain, netIface, d)...); err != nil {
				return err
			}
		}
		if err := bin("-A", chain, "-i", wgIface, "-o", netIface, "-j", "ACCEPT"); err != nil {
			return err
		}
		if err := bin("-A", chain, "-i", wgIface, "-j", "DROP"); err != nil {
			return err
		}
	}
	return nil
}

func ensureTunnelsFwdChain(bin func(...string) error, chain string) error {
	_ = bin("-N", chain)
	if err := bin("-F", chain); err != nil {
		if nerr := bin("-N", chain); nerr != nil {
			return err
		}
	}
	for {
		if err := bin("-D", "FORWARD", "-j", chain); err != nil {
			break
		}
	}
	return bin("-I", "FORWARD", "1", "-j", chain)
}

// PreviewRules ...
func PreviewRules(cfg *Config) []string {
	var lines []string
	for _, kv := range forwardingSysctls(cfg) {
		lines = append(lines, "sysctl "+kv[0]+"="+kv[1])
	}
	lines = append(lines, previewInputLines(cfg)...)
	lines = append(lines, previewForwardLines(cfg)...)
	lines = append(lines, previewNATLines(cfg)...)
	return lines
}

// forwardingSysctls is applied with the iptables rules. The kernel takes the
// max of conf/all and conf/<iface> for rp_filter, so both must be loose or a
// packet that enters and leaves wg0 is dropped before FORWARD.
func forwardingSysctls(cfg *Config) [][2]string {
	out := [][2]string{
		{"net.ipv4.ip_forward", "1"},
		{"net.ipv4.conf.all.rp_filter", "0"},
		{"net.ipv4.conf.default.rp_filter", "0"},
	}
	if cfg.WireGuardIface != "" {
		out = append(out, [2]string{"net.ipv4.conf." + cfg.WireGuardIface + ".rp_filter", "0"})
	}
	if cfg.WireGuardSubnet6 != "" {
		out = append(out, [2]string{"net.ipv6.conf.all.forwarding", "1"})
	}
	return out
}

func enableForwarding(cfg *Config) error {
	for _, kv := range forwardingSysctls(cfg) {
		path := "/proc/sys/" + strings.ReplaceAll(kv[0], ".", "/")
		if err := os.WriteFile(path, []byte(kv[1]+"\n"), 0o644); err != nil {
			return fmt.Errorf("set %s=%s: %w", kv[0], kv[1], err)
		}
	}
	return nil
}

func previewInputLines(cfg *Config) []string {
	var lines []string
	portStr := fmt.Sprintf("%d", cfg.WireGuardPort)
	wg := cfg.WireGuardIface

	for _, bin := range []string{"iptables", "ip6tables"} {
		lines = append(lines,
			fmt.Sprintf("%s -A INPUT -p udp --dport %s -j ACCEPT", bin, portStr),
			fmt.Sprintf("%s -I INPUT -i %s -j DROP", bin, wg),
		)
	}
	if cfg.WireGuardMeshPort > 0 {
		mesh := meshIface(cfg)
		for _, bin := range []string{"iptables", "ip6tables"} {
			lines = append(lines,
				fmt.Sprintf("%s -I INPUT -i %s -j DROP", bin, mesh),
			)
		}
	}
	return lines
}

func previewForwardLines(cfg *Config) []string {
	var lines []string
	wg := cfg.WireGuardIface
	internetIface := cfg.InternetIface
	chain := tunnelsFwdChainName(wg)
	drop4, drop6, dropErr := egressDropCIDRs(cfg)
	if dropErr != nil {
		WARN("host egress prefixes: ", dropErr)
	}
	forwardBins := []string{"iptables"}
	if cfg.WireGuardSubnet6 != "" {
		forwardBins = append(forwardBins, "ip6tables")
	}
	for _, bin := range forwardBins {
		lines = append(lines, fmt.Sprintf("%s -I FORWARD 1 -j %s", bin, chain))
		lines = append(lines,
			fmt.Sprintf("%s -A %s -i %s -o %s -j ACCEPT", bin, chain, wg, wg),
			fmt.Sprintf("%s -A %s -i %s -o %s -m state --state RELATED,ESTABLISHED -j ACCEPT", bin, chain, internetIface, wg),
			fmt.Sprintf("%s -A %s -i %s -o %s -j DROP", bin, chain, internetIface, wg),
		)
		if cfg.WireGuardMeshPort > 0 {
			mesh := meshIface(cfg)
			lines = append(lines,
				fmt.Sprintf("%s -A %s -i %s -o %s -j ACCEPT", bin, chain, mesh, wg),
				fmt.Sprintf("%s -A %s -i %s -o %s -j ACCEPT", bin, chain, wg, mesh),
				fmt.Sprintf("%s -A %s -i %s -j DROP", bin, chain, mesh),
			)
		}
		cidrs := drop4
		if bin == "ip6tables" {
			cidrs = drop6
		}
		for _, d := range cidrs {
			lines = append(lines, fmt.Sprintf("%s %s", bin, strings.Join(destDropArgs(chain, internetIface, d), " ")))
		}
		lines = append(lines,
			fmt.Sprintf("%s -A %s -i %s -o %s -j ACCEPT", bin, chain, wg, internetIface),
			fmt.Sprintf("%s -A %s -i %s -j DROP", bin, chain, wg),
		)
	}
	return lines
}

func previewNATLines(cfg *Config) []string {
	var lines []string
	wg := cfg.WireGuardIface
	internetIface := cfg.InternetIface
	if cfg.WireGuardSubnet != "" {
		lines = append(lines, "iptables "+strings.Join(masqueradeArgs("-A", cfg.WireGuardSubnet, internetIface), " "))
	}

	if cfg.WireGuardSubnet6 != "" {
		lines = append(lines,
			fmt.Sprintf("ip6tables -t nat -A POSTROUTING -s %s -o %s -j MASQUERADE", cfg.WireGuardSubnet6, internetIface))
	} else {
		lines = append(lines,
			fmt.Sprintf("ip6tables -A FORWARD -i %s -j DROP", wg),
			fmt.Sprintf("ip6tables -A FORWARD -o %s -j DROP", wg),
		)
	}
	return lines
}

func addMasquerade(subnet, iface string) error {
	return execIPTables(masqueradeArgs("-A", subnet, iface)...)
}

func masqueradeArgs(action, subnet, iface string) []string {
	return []string{"-t", "nat", action, "POSTROUTING", "-s", subnet, "-o", iface, "-j", "MASQUERADE"}
}

func addMasquerade6(subnet6, iface string) error {
	return execIP6Tables("-t", "nat", "-A", "POSTROUTING", "-s", subnet6, "-o", iface, "-j", "MASQUERADE")
}

func addIPv6Drop(wgIface string) error {
	if err := execIP6Tables("-A", "FORWARD", "-i", wgIface, "-j", "DROP"); err != nil {
		return err
	}
	return execIP6Tables("-A", "FORWARD", "-o", wgIface, "-j", "DROP")
}

func execIPTables(args ...string) error {
	out, err := exec.Command("iptables", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables %v: %w: %s", args, err, string(out))
	}
	return nil
}

func execIP6Tables(args ...string) error {
	out, err := exec.Command("ip6tables", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ip6tables %v: %w: %s", args, err, string(out))
	}
	return nil
}

func firstHost(n *net.IPNet) net.IP {
	return types.IPv4Gateway(n)
}

func firstHost6(n *net.IPNet) net.IP {
	ip := make(net.IP, net.IPv6len)
	copy(ip, n.IP.To16())
	for i := 0; i < net.IPv6len; i++ {
		ip[i] &= n.Mask[i]
	}
	for i := net.IPv6len - 1; i >= 0; i-- {
		ip[i]++
		if ip[i] != 0 {
			break
		}
	}
	return ip
}

func maskBits(mask net.IPMask) int {
	ones, _ := mask.Size()
	return ones
}
