//go:build freebsd || linux || openbsd

package client

import (
	"net"
	"strconv"
	"strings"

	"github.com/vishvananda/netlink"
)

// addIPv4DevRoute installs dst on ifName with no gateway. A connected
// LAN prefix must not be able to swallow the tunnel subnet or the
// addresses the allow list announces.
func addIPv4DevRoute(network, ifName string) error {
	link, err := netlink.LinkByName(ifName)
	if err != nil {
		return err
	}
	_, dst, err := net.ParseCIDR(network)
	if err != nil {
		return err
	}
	r := &netlink.Route{
		LinkIndex: link.Attrs().Index,
		Dst:       dst,
		Scope:     netlink.SCOPE_LINK,
	}
	if err := netlink.RouteReplace(r); err != nil {
		if strings.Contains(err.Error(), "exists") {
			return nil
		}
		return err
	}
	return nil
}

func addIPv4Route(
	network string,
	ifName string,
	gateway string,
	metric string,
) (err error) {
	if ipv4HostOnLink(network) {
		DEBUG("skip route add, dest on-link: ", network)
		return nil
	}

	mInt, err := strconv.Atoi(metric)
	if err != nil {
		return err
	}

	r := new(netlink.Route)
	if network == "default" {
		_, r.Dst, _ = net.ParseCIDR("0.0.0.0/0")
	} else {
		_, r.Dst, err = net.ParseCIDR(network)
		if err != nil {
			return err
		}
	}

	r.Priority = mInt
	if gw := net.ParseIP(gateway); gw != nil {
		r.Gw = gw.To4()
	}

	if ifName != "" {
		link, lerr := netlink.LinkByName(ifName)
		if lerr != nil {
			return lerr
		}
		r.LinkIndex = link.Attrs().Index
		already, err := replaceConflictingIPv4Route(r, network, gateway, metric)
		if err != nil {
			return err
		}
		if already {
			return nil
		}
	} else {
		_ = delIPv4Route(network, gateway, metric)
	}

	err = netlink.RouteReplace(r)
	if err != nil {
		if strings.Contains(err.Error(), "exists") {
			DEBUG("IPv4 route already exists")
			return nil
		}
		return err
	}

	DEBUG(
		"ip ",
		"route ",
		"add ",
		network,
		" via ",
		gateway,
		" dev ",
		ifName,
		" metric ",
		metric,
	)
	return
}

func replaceConflictingIPv4Route(r *netlink.Route, network, gateway, metric string) (alreadyPresent bool, err error) {
	if r.Dst == nil {
		return false, nil
	}
	ones, bits := r.Dst.Mask.Size()
	if ones == bits {
		existing, _ := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Dst: r.Dst}, netlink.RT_FILTER_DST)
		if len(existing) == 1 && existing[0].LinkIndex == r.LinkIndex &&
			existing[0].Gw != nil && r.Gw != nil && existing[0].Gw.Equal(r.Gw) {
			return true, nil
		}
		for i := range existing {
			_ = netlink.RouteDel(&existing[i])
		}
		return false, nil
	}
	_ = delIPv4Route(network, gateway, metric)
	return false, nil
}

func addIPv6Route(
	network string,
	ifName string,
	gateway string,
	metric string,
) (err error) {
	_ = delIPv6Route(network, gateway, metric)

	link, err := netlink.LinkByName(ifName)
	if err != nil {
		return err
	}

	mInt, err := strconv.Atoi(metric)
	if err != nil {
		return err
	}

	r := new(netlink.Route)
	r.LinkIndex = link.Attrs().Index
	r.Priority = mInt
	if network == "default" {
		_, r.Dst, _ = net.ParseCIDR("::/0")
	} else {
		_, r.Dst, err = net.ParseCIDR(network)
		if err != nil {
			return err
		}

	}

	err = netlink.RouteAdd(r)
	if err != nil {
		if strings.Contains(err.Error(), "exists") {
			DEBUG("default ipv6 route already exists")
			return nil
		}
		if strings.Contains(err.Error(), "permission denied") {
			DEBUG("missing permission or ipv6 disabled when adding ipv6 route")
			return nil
		}
		return err
	}

	DEBUG(
		"ip ",
		"-6 ",
		"route ",
		"add ",
		network,
		" via ",
		gateway,
		" metric ",
		metric,
	)

	return
}

func delIPv4Route(network string, gateway string, metric string) (err error) {
	mInt, err := strconv.Atoi(metric)
	if err != nil {
		return err
	}

	r := new(netlink.Route)
	if network == "default" {
		_, r.Dst, _ = net.ParseCIDR("0.0.0.0/0")
	} else {
		_, r.Dst, err = net.ParseCIDR(network)
		if err != nil {
			return err
		}
	}

	r.Priority = mInt
	r.Gw = net.ParseIP(gateway).To4()

	DEBUG("DEL ROUTE: ", r)
	err = netlink.RouteDel(r)
	if err != nil {
		return err
	}

	return
}

func delIPv6Route(network string, gateway string, metric string) (err error) {
	mInt, err := strconv.Atoi(metric)
	if err != nil {
		return err
	}

	r := new(netlink.Route)
	if network == "default" {
		_, r.Dst, _ = net.ParseCIDR("::/0")
	} else {
		_, r.Dst, err = net.ParseCIDR(network)
		if err != nil {
			return err
		}
	}

	r.Priority = mInt
	r.Gw = net.ParseIP(gateway).To16()

	DEBUG("DEL IPv6 ROUTE: ", r)
	err = netlink.RouteDel(r)
	if err != nil {
		return err
	}

	return
}

// AdjustRoutersForTunneling ...
func AdjustRoutersForTunneling() (err error) {
	defer RecoverAndLog()

	links, _ := netlink.LinkList()
	for _, v := range links {

		routes, _ := netlink.RouteList(v, netlink.FAMILY_V4)
		for i := range routes {
			r := routes[i]
			if r.Dst == nil && r.Priority < 2 {
				DEBUG("Adjusting Default Route: ", r)
				_ = netlink.RouteDel(&r)
				r.Priority = 100
				_ = netlink.RouteAdd(&r)
			}
		}
	}

	return
}
