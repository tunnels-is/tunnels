package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/tunnels-is/tunnels/punch"
)

// MinimalCredentials is the file written by cmd/provision.
type MinimalCredentials struct {
	UserID           string   `json:"UserID"`
	DeviceID         string   `json:"DeviceID"`
	ServerID         string   `json:"ServerID"`
	Tag              string   `json:"Tag"`
	WireGuardPrivKey string   `json:"WireGuardPrivKey"`
	WireGuardPubKey  string   `json:"WireGuardPubKey"`
	WireGuardIP      string   `json:"WireGuardIP"`
	WireGuardIPv6    string   `json:"WireGuardIPv6,omitempty"`
	ServerPubKey     string   `json:"ServerPubKey"`
	ServerIP         string   `json:"ServerIP"`
	ServerPort       string   `json:"ServerPort"`
	ServerSubnet     string   `json:"ServerSubnet"`
	ServerSubnet6    string   `json:"ServerSubnet6,omitempty"`
	WANCIDR          string   `json:"WANCIDR,omitempty"`
	DiscoKey         string   `json:"DiscoKey"`
	Allow            []string `json:"Allow"`
}

const minimalIFName = "tnl0"

var activeMinimal *MinimalCredentials

func reconnectConnect(cr *ConnectionRequest) (int, error) {
	if activeMinimal != nil {
		return connectMinimal(*activeMinimal)
	}
	return PublicConnect(cr)
}

// StartMinimal connects from a provisioned credentials file.
// It logs errors to the console, does not start DNS, and reconnects after the tunnel drops.
func StartMinimal(path string) error {
	cred, err := loadMinimalCredentials(path)
	if err != nil {
		return err
	}
	if err := cred.validate(); err != nil {
		return err
	}
	activeMinimal = &cred
	CONFIG.Store(minimalConfig())

	_ = OSSpecificInit()
	AdminCheck()

	CancelContext, CancelFunc = context.WithCancel(GlobalContext)
	quit = make(chan os.Signal, 10)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGILL)

	go func() {
		defer RecoverAndLog()
		StartLogQueueProcessor()
	}()

	go maintainMinimal(cred)
	runMinimalLoop()
	return nil
}

func minimalConfig() *Config {
	return &Config{
		ConsoleLogging: true,
		ConsoleLogOnly: true,
		ErrorLogging:   true,
		InfoLogging:    true,
		DisableDNS:     true,
	}
}

func loadMinimalCredentials(path string) (MinimalCredentials, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return MinimalCredentials{}, err
	}
	var cred MinimalCredentials
	if err := json.Unmarshal(raw, &cred); err != nil {
		return MinimalCredentials{}, fmt.Errorf("credentials file: %w", err)
	}
	return cred, nil
}

func (c MinimalCredentials) validate() error {
	if _, err := uuid.Parse(c.DeviceID); err != nil {
		return fmt.Errorf("device id: %w", err)
	}
	if _, err := uuid.Parse(c.ServerID); err != nil {
		return fmt.Errorf("server id: %w", err)
	}
	if err := validateKey(c.WireGuardPrivKey, "wireguard private key"); err != nil {
		return err
	}
	if err := validateKey(c.WireGuardPubKey, "wireguard public key"); err != nil {
		return err
	}
	if err := validateKey(c.ServerPubKey, "server public key"); err != nil {
		return err
	}
	if _, err := punch.DecodeKey(c.DiscoKey); err != nil {
		return fmt.Errorf("disco key: %w", err)
	}
	ip, err := netip.ParseAddr(c.WireGuardIP)
	if err != nil || !ip.Is4() {
		return fmt.Errorf("wireguard address must be an IPv4 address")
	}
	serverIP, err := netip.ParseAddr(c.ServerIP)
	if err != nil || !serverIP.Is4() {
		return fmt.Errorf("server address must be an IPv4 address")
	}
	if _, err := netip.ParseAddrPort(net.JoinHostPort(c.ServerIP, c.ServerPort)); err != nil {
		return fmt.Errorf("server endpoint: %w", err)
	}
	if _, err := netip.ParsePrefix(c.ServerSubnet); err != nil {
		return fmt.Errorf("server subnet: %w", err)
	}
	for _, entry := range c.Allow {
		if strings.ContainsAny(entry, "/:") {
			return fmt.Errorf("allow list accepts IPv4 addresses only, not %q", entry)
		}
		addr, addrErr := netip.ParseAddr(entry)
		if addrErr != nil || !addr.Is4() {
			return fmt.Errorf("allow list accepts IPv4 addresses only, not %q", entry)
		}
	}
	return nil
}

func validateKey(b64, name string) error {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != 32 {
		return fmt.Errorf("%s must be 32-byte base64", name)
	}
	return nil
}

func maintainMinimal(cred MinimalCredentials) {
	defer RecoverAndLog()
	backoff := 2 * time.Second
	for {
		if minimalTunnelUp(cred.tag()) {
			return
		}
		_, err := connectMinimal(cred)
		if err == nil {
			INFO("minimal: connected ", cred.tag(), " ", cred.WireGuardIP, " via ", cred.ServerIP, ":", cred.ServerPort)
			return
		}
		ERROR("minimal connect: ", err)
		select {
		case <-CancelContext.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (c MinimalCredentials) tag() string {
	tag := strings.TrimSpace(c.Tag)
	if tag == "" {
		return "minimal"
	}
	return tag
}

func minimalTunnelUp(tag string) bool {
	up := false
	tunnelMapRange(func(tun *TUN) bool {
		meta := tun.meta.Load()
		if meta != nil && meta.Tag == tag && tun.GetState() >= TunnelConnected {
			up = true
			return false
		}
		return true
	})
	return up
}

func runMinimalLoop() {
	defer RecoverAndLog()
mainLoop:
	for {
		select {
		case high := <-highPriorityChannel:
			go high.method()
			continue mainLoop
		case med := <-mediumPriorityChannel:
			go med.method()
			continue mainLoop
		case low := <-lowPriorityChannel:
			go low.method()
			continue mainLoop
		default:
		}

		select {
		case sig := <-quit:
			DEBUG("", "exit signal caught: ", sig.String())
			CancelFunc()
			CleanupOnClose()
			os.Exit(1)
		case tun := <-tunnelMonitor:
			go handleTunnelDeath(tun)
		case signal := <-concurrencyMonitor:
			ROUTINE(signal.tag)
			go signal.execute()
		default:
			time.Sleep(200 * time.Millisecond)
		}
	}
}

func connectMinimal(cred MinimalCredentials) (int, error) {
	if err := cred.validate(); err != nil {
		return 400, err
	}
	if !IsConnecting.CompareAndSwap(false, true) {
		return 400, errors.New("already connecting")
	}
	defer IsConnecting.Store(false)
	defer RecoverAndLog()

	state, gateway, err := requirePhysicalGateway()
	if err != nil {
		return 502, err
	}
	if gateway.To4() == nil {
		return 502, errors.New("default gateway is not IPv4")
	}

	meta := minimalMeta(cred)
	if meta == nil {
		return 500, errors.New("unable to build tunnel")
	}
	code, err := PreConnectCheck(meta)
	if err != nil {
		return code, err
	}

	cr := &ConnectionRequest{
		Tag:      meta.Tag,
		ServerID: cred.ServerID,
		ServerIP: cred.ServerIP,
	}
	wgCfg := &wgServerConfig{
		WireGuardPubKey:  cred.ServerPubKey,
		WireGuardPort:    cred.ServerPort,
		ServerIP:         cred.ServerIP,
		WireGuardIP:      cred.WireGuardIP,
		WireGuardSubnet:  cred.ServerSubnet,
		WireGuardSubnet6: cred.ServerSubnet6,
		WANCIDR:          cred.WANCIDR,
		EnableFirewall:   true,
		DiscoKey:         cred.DiscoKey,
	}
	if err := validateWGServerConfig(wgCfg.WireGuardIP, cr.ServerIP, wgCfg.WireGuardSubnet, wgCfg.WireGuardSubnet6, wgCfg.WANCIDR); err != nil {
		return 502, err
	}
	if err := validateWGPort(wgCfg.WireGuardPort); err != nil {
		return 502, err
	}

	ifNamePtr := state.DefaultInterfaceName.Load()
	if ifNamePtr == nil {
		return 502, errors.New("no default interface")
	}

	oldTunnel := findReplaceableTunnel(meta.Tag)
	tunnel := new(TUN)
	tunnel.meta.Store(meta)
	tunnel.CR = cr
	tunnel.deviceID = cred.DeviceID
	tunnel.discoKey = cred.DiscoKey
	tunnel.minimalDevice = &LocalDevice{
		ID:               cred.DeviceID,
		ServerID:         cred.ServerID,
		Tag:              meta.Tag,
		WireGuardPrivKey: cred.WireGuardPrivKey,
		WireGuardPubKey:  cred.WireGuardPubKey,
		WireGuardIP:      cred.WireGuardIP,
	}
	tunnel.ServerResponse = serverResponseFromWG(cr, wgCfg)

	if err := InitializeTunnelFromCRR(tunnel); err != nil {
		return 502, err
	}
	if err := pinServerProtectRoutes(cr, tunnel, wgCfg, *ifNamePtr, gateway.To4()); err != nil {
		return 502, err
	}
	success := false
	defer func() {
		if !success {
			removeEndpointProtect()
		}
	}()

	ipcConf, err := encodeWGSessionIPC(cred.WireGuardPrivKey, cred.ServerPubKey, cred.ServerIP, cred.ServerPort)
	if err != nil {
		return 502, err
	}
	linkMTU := resolvedMTU(meta, cred.ServerIP, cred.ServerPort)

	if handled, code, err := tryReplaceLiveWG(oldTunnel, tunnel, wgCfg, meta, ipcConf, state, linkMTU); handled {
		success = err == nil && code == 200
		return code, err
	}
	if replaced, code, err := tryReuseStickyTUN(oldTunnel, tunnel, wgCfg, meta, ipcConf, linkMTU); replaced {
		success = err == nil && code == 200
		return code, err
	}
	if oldTunnel != nil {
		oldTunnel.SetState(TunnelDisconnecting)
		destroyReusablePath(oldTunnel)
	}
	if err := createFreshWG(tunnel, wgCfg, meta, ipcConf, linkMTU); err != nil {
		ERROR("minimal tunnel: ", err)
		return 502, err
	}
	startLiveSession(tunnel)
	if oldTunnel != nil {
		Disconnect(oldTunnel.ID, true)
	}
	success = true
	return 200, nil
}

func minimalMeta(cred MinimalCredentials) *TunnelMeta {
	meta := createTunnel()
	if meta == nil {
		return nil
	}
	meta.Tag = cred.tag()
	meta.IFName = minimalIFName
	meta.EnableDefaultRoute = false
	meta.EnableWAN = false
	meta.DNSBlocking = false
	meta.LocalhostNat = false
	meta.AutoReconnect = true
	meta.ServerID = cred.ServerID
	meta.AllowedHosts = append([]string(nil), cred.Allow...)
	return meta
}
