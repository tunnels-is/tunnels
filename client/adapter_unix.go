//go:build freebsd || linux || openbsd

package client

import (
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/vishvananda/netlink"
)

type adapter struct {
	tunnel atomic.Pointer[*TUN]

	Name        string
	IPv4Address string
	IPv6Address string
	NetMask     string
	TxQueuelen  int32
	MTU         int32
	Gateway     string

	Multiqueue bool
	User       uint
	Group      uint
	TunnelFile string
	RWC        io.ReadWriteCloser
	FD         uintptr
}

// Close ...
func (t *adapter) Close() error {
	if t.RWC != nil {
		return t.RWC.Close()
	}
	return nil
}

type syscallCreateIF struct {
	Name  [0x10]byte
	Flags uint16
	pad   [0x28 - 0x10 - 2]byte
}

// Create ...
func (t *adapter) Create() (err error) {
	if t.TunnelFile == "" {
		t.TunnelFile = "/dev/net/tun"
	}

	INFO("about to open device: ", t.TunnelFile)
	fd, err := syscall.Open(t.TunnelFile, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		ERROR("erro opening device: ", t.TunnelFile, " || err: ", err)
		return err
	}

	t.FD = uintptr(fd)

	var flags uint16 = 0x1000
	flags |= 0x0001
	if t.Multiqueue {
		flags |= 0x0100
	}

	var req syscallCreateIF
	req.Flags = flags
	copy(req.Name[:], []byte(t.Name))

	if err = tunnelCtl(t.FD, syscall.TUNSETIFF, uintptr(unsafe.Pointer(&req))); err != nil {
		return err
	}

	if t.User != 0 {
		if err = tunnelCtl(t.FD, syscall.TUNSETOWNER, uintptr(t.User)); err != nil {
			return err
		}
	}

	if t.Group != 0 {
		if err = tunnelCtl(t.FD, syscall.TUNSETGROUP, uintptr(t.Group)); err != nil {
			return err
		}
	}

	t.RWC = os.NewFile(t.FD, "tun_"+t.Name)

	return
}

type syscallSetFlags struct {
	Name  [16]byte
	Flags int16
}

type syscallAddAddrV4 struct {
	Name [16]byte
	syscall.RawSockaddrInet4
}

// Addr ...
func (t *adapter) Addr() (err error) {
	var ifr syscallAddAddrV4
	ifr.Port = 0
	ifr.Family = syscall.AF_INET

	copy(ifr.Name[:], []byte(t.Name))
	copy(ifr.Addr[:], net.ParseIP(t.IPv4Address).To4())

	if err = socketCtl(
		syscall.SIOCSIFADDR,
		uintptr(unsafe.Pointer(&ifr)),
	); err != nil {
		return
	}

	return
}

// AddrV6 ...
func (t *adapter) AddrV6() (err error) {
	link, err := netlink.LinkByName(t.Name)
	if err != nil {
		return err
	}

	ipv6, ipv6Net, err := net.ParseCIDR(t.IPv6Address + "/64")
	if err != nil {
		ipv6 = net.ParseIP(t.IPv6Address)
		if ipv6 == nil {
			return errors.New("invalid IPv6 address")
		}
		_, ipv6Net, _ = net.ParseCIDR(t.IPv6Address + "/64")
	}

	addr := &netlink.Addr{
		IPNet: &net.IPNet{
			IP:   ipv6,
			Mask: ipv6Net.Mask,
		},
	}

	err = netlink.AddrAdd(link, addr)
	if err != nil && !strings.Contains(err.Error(), "exists") && !strings.Contains(err.Error(), "permission denied") {
		return err
	}

	DEBUG("Added IPv6 address ", t.IPv6Address, " to interface ", t.Name)

	return nil
}

// Up ...
func (t *adapter) Up() (err error) {
	var ifr syscallSetFlags

	copy(ifr.Name[:], []byte(t.Name))
	ifr.Flags |= 0x1

	if err = socketCtl(
		syscall.SIOCSIFFLAGS,
		uintptr(unsafe.Pointer(&ifr)),
	); err != nil {
		return
	}

	return
}

type syscallChangeMTU struct {
	Name [16]byte
	MTU  int32
}

// SetMTU ...
func (t *adapter) SetMTU() (err error) {
	var ifr syscallChangeMTU
	copy(ifr.Name[:], []byte(t.Name))
	ifr.MTU = t.MTU

	if err = socketCtl(
		syscall.SIOCSIFMTU,
		uintptr(unsafe.Pointer(&ifr)),
	); err != nil {
		return
	}

	return
}

type syscallChangeTXQueueLen struct {
	Name       [16]byte
	TxQueueLen int32
}

// SetTXQueueLen ...
func (t *adapter) SetTXQueueLen() (err error) {
	var ifr syscallChangeTXQueueLen
	copy(ifr.Name[:], []byte(t.Name))
	ifr.TxQueueLen = t.TxQueuelen

	if err = socketCtl(
		syscall.SIOCSIFTXQLEN,
		uintptr(unsafe.Pointer(&ifr)),
	); err != nil {
		return
	}

	return
}

// Delete ...
func (t *adapter) Delete() (err error) {
	var ifr syscallSetFlags
	DOR := 1 << 17

	copy(ifr.Name[:], []byte(t.Name))
	ifr.Flags |= 0x0
	ifr.Flags = int16(DOR)

	if err = socketCtl(
		syscall.SIOCSIFFLAGS,
		uintptr(unsafe.Pointer(&ifr)),
	); err != nil {
		return
	}

	_ = exec.Command("ip", "link", "delete", t.Name).Run()

	return
}

func (t *adapter) configureAdapter() (err error) {
	err = t.Addr()
	if err != nil {
		return
	}

	if t.IPv6Address != "" {
		err = t.AddrV6()
		if err != nil {
			DEBUG("Unable to add IPv6 address, maybe IPv6 is turned off ?, err : ", err)
			return
		}
	}

	err = t.Up()
	if err != nil {
		return
	}
	err = t.SetMTU()
	if err != nil {
		return
	}

	if txErr := t.SetTXQueueLen(); txErr != nil {
		ERROR("unable to set tx queue length (continuing): ", txErr)
	}

	return
}

func (t *adapter) applyTunnelRoutes(tun *TUN) (err error) {
	meta := tun.meta.Load()
	if meta.EnableDefaultRoute {
		err = addIPv4Route("default", "", t.IPv4Address, "0")
		if err != nil {
			return err
		}

		if t.IPv6Address != "" {
			iperr := addIPv6Route("default", t.Name, t.IPv6Address, "0")
			if iperr != nil {
				DEBUG("Unable to add IPv6 route, maybe IPv6 is turned off ?, err : ", iperr)
			}
		}
	}

	if sub := tun.ServerResponse.WireGuardSubnet; sub != "" {
		if err = addIPv4DevRoute(sub, t.Name); err != nil {
			return err
		}
		if gw, gerr := wgServerGatewayIP(sub); gerr == nil {
			if err = addIPv4DevRoute(gw.String()+"/32", t.Name); err != nil {
				return err
			}
		}
		if meta != nil {
			for _, host := range meta.AllowedHosts {
				ip := allowHostIP(host)
				if ip == "" {
					continue
				}
				if err = addIPv4DevRoute(ip+"/32", t.Name); err != nil {
					return err
				}
			}
		}
	}
	if sub6 := tun.ServerResponse.WireGuardSubnet6; sub6 != "" && t.IPv6Address != "" {
		iperr := addIPv6Route(sub6, t.Name, t.IPv6Address, "0")
		if iperr != nil {
			DEBUG("Unable to add IPv6 WireGuard subnet route, err : ", iperr)
		}
	}

	if meta.EnableWAN {
		if wan := tun.ServerResponse.WANCIDR; wan != "" {
			err = addIPv4Route(wan, "", t.IPv4Address, "0")
			if err != nil {
				return err
			}
		}
	}

	for _, n := range tun.ServerResponse.Networks {
		if n.Nat != "" {
			err = addIPv4Route(n.Nat, "", t.IPv4Address, "0")
			if err != nil {
				return err
			}
		}
	}

	for _, v := range tun.ServerResponse.Routes {
		err = addIPv4Route(v.Address, "", t.IPv4Address, v.Metric)
		if err != nil {
			return err
		}
	}

	return
}

// Connect ...
func (t *adapter) Connect(tun *TUN) (err error) {
	err = t.configureAdapter()
	if err != nil {
		return
	}

	return t.applyTunnelRoutes(tun)
}

// Disconnect ...
func (t *adapter) Disconnect(tun *TUN) (err error) {
	defer RecoverAndLog()
	if tun.wgDevice != nil {
		tun.wgDevice.Close()
	}

	err = t.Close()
	if err != nil {
		ERROR("unable to close the interface", err)
	}

	_ = t.Delete()

	return
}

func tunnelCtl(fd uintptr, request uintptr, argp uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(request), argp)
	if errno != 0 {
		return os.NewSyscallError("ioctl", errno)
	}
	return nil
}

func socketCtl(request uintptr, argp uintptr) error {
	fd, err := syscall.Socket(
		syscall.AF_INET,
		syscall.SOCK_DGRAM,
		syscall.IPPROTO_IP,
	)
	defer syscall.Close(fd)
	if err != nil {
		return err
	}

	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(request), argp)
	if errno != 0 {
		return os.NewSyscallError("ioctl", errno)
	}
	return nil
}
