package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/curve25519"
)

type credentials struct {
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

type createRequest struct {
	DeviceToken string         `json:"DeviceToken"`
	UID         string         `json:"UID"`
	Device      map[string]any `json:"Device"`
}

type createResponse struct {
	Device        *createdDevice `json:"Device"`
	ServerPubKey  string         `json:"ServerPubKey"`
	ServerPort    string         `json:"ServerPort"`
	ServerIP      string         `json:"ServerIP"`
	ServerSubnet  string         `json:"ServerSubnet"`
	ServerSubnet6 string         `json:"ServerSubnet6"`
	WANCIDR       string         `json:"WANCIDR"`
}

type createdDevice struct {
	ID            uuid.UUID `json:"_id"`
	Tag           string    `json:"Tag"`
	UserID        uuid.UUID `json:"UserID"`
	ServerID      uuid.UUID `json:"ServerID"`
	WireGuardKey  string    `json:"WireGuardKey"`
	WireGuardIP   string    `json:"WireGuardIP"`
	WireGuardIPv6 string    `json:"WireGuardIPv6"`
}

type errorResponse struct {
	Error string `json:"Error"`
}

func main() {
	apiKey := flag.String("apiKey", os.Getenv("TUNNELS_API_KEY"), "user API key used to create the device")
	userID := flag.String("user", "", "user id that owns the device")
	serverID := flag.String("server", "", "server id the device connects to")
	tag := flag.String("tag", "", "device tag")
	host := flag.String("host", "api.tunnels.is", "controller host, used when -url is empty")
	port := flag.String("port", "443", "controller port, used when -url is empty")
	controllerURL := flag.String("url", "", "controller base URL, for example https://tunnels.cln.is. When set, -host and -port are ignored. A hostname in this URL is written to ServerIP; an IP leaves the controller address.")
	allow := flag.String("allow", "", "comma-separated tunnel IPv4 addresses this device may reach, for example 10.0.1.4,10.0.1.3")
	serverHost := flag.String("serverHost", "", "VPN server hostname or IPv4 address written to ServerIP. When empty, the controller IP is used.")
	flag.Parse()

	if err := run(*apiKey, *userID, *serverID, *tag, *host, *port, *controllerURL, *allow, *serverHost, nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(apiKey, userID, serverID, tag, host, port, controllerURL, allowRaw, serverHost string, client *http.Client) error {
	apiKey = strings.TrimSpace(apiKey)
	userID = strings.TrimSpace(userID)
	serverID = strings.TrimSpace(serverID)
	tag = strings.TrimSpace(tag)
	if apiKey == "" || userID == "" || serverID == "" || tag == "" {
		return fmt.Errorf("apiKey, user, server, and tag are required")
	}
	base, err := resolveControllerBase(controllerURL, host, port)
	if err != nil {
		return err
	}
	allow, err := parseAllow(allowRaw)
	if err != nil {
		return err
	}
	if _, err := uuid.Parse(userID); err != nil {
		return fmt.Errorf("user id: %w", err)
	}
	if _, err := uuid.Parse(serverID); err != nil {
		return fmt.Errorf("server id: %w", err)
	}

	dir, err := executableDir()
	if err != nil {
		return err
	}
	cred, err := createDevice(client, base+"/client/device/create", apiKey, userID, serverID, tag)
	if err != nil {
		return err
	}
	disco, err := fetchDiscoKey(client, base, apiKey, userID, serverID, cred.WireGuardPubKey)
	if err != nil {
		return err
	}
	cred.DiscoKey = disco
	cred.Allow = allow
	if err := applyServerHost(&cred, serverEndpoint(controllerURL, serverHost)); err != nil {
		return err
	}
	path, err := writeCredentials(dir, cred)
	if err != nil {
		return err
	}
	fmt.Printf("wrote %s device %s address %s\n", path, cred.DeviceID, cred.WireGuardIP)
	return nil
}

func createDevice(client *http.Client, url, apiKey, userID, serverID, tag string) (credentials, error) {
	priv, pub, err := newWireGuardKey()
	if err != nil {
		return credentials{}, err
	}
	body, err := json.Marshal(createRequest{
		DeviceToken: apiKey,
		UID:         userID,
		Device: map[string]any{
			"Tag":          tag,
			"ServerID":     serverID,
			"WireGuardKey": pub,
		},
	})
	if err != nil {
		return credentials{}, err
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return credentials{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Device-Token", apiKey)
	req.Header.Set("X-UID", userID)

	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return credentials{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return credentials{}, err
	}
	if resp.StatusCode != http.StatusOK {
		var er errorResponse
		_ = json.Unmarshal(raw, &er)
		if er.Error == "" {
			er.Error = resp.Status
		}
		return credentials{}, fmt.Errorf("create device: %s", er.Error)
	}

	var created createResponse
	if err := json.Unmarshal(raw, &created); err != nil {
		return credentials{}, fmt.Errorf("decode create device response: %w", err)
	}
	if created.Device == nil || created.Device.ID == uuid.Nil {
		return credentials{}, fmt.Errorf("controller returned no device")
	}
	if created.Device.WireGuardIP == "" {
		return credentials{}, fmt.Errorf("controller did not assign a WireGuard address")
	}
	return credentials{
		UserID:           userID,
		DeviceID:         created.Device.ID.String(),
		ServerID:         serverID,
		Tag:              tag,
		WireGuardPrivKey: priv,
		WireGuardPubKey:  pub,
		WireGuardIP:      created.Device.WireGuardIP,
		WireGuardIPv6:    created.Device.WireGuardIPv6,
		ServerPubKey:     created.ServerPubKey,
		ServerIP:         created.ServerIP,
		ServerPort:       created.ServerPort,
		ServerSubnet:     created.ServerSubnet,
		ServerSubnet6:    created.ServerSubnet6,
		WANCIDR:          created.WANCIDR,
	}, nil
}

func fetchDiscoKey(client *http.Client, base, apiKey, userID, serverID, pub string) (string, error) {
	endpoint := base + "/client/wg/config?serverID=" + url.QueryEscape(serverID) + "&pubKey=" + url.QueryEscape(pub)
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-Device-Token", apiKey)
	req.Header.Set("X-UID", userID)
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		var er errorResponse
		_ = json.Unmarshal(raw, &er)
		if er.Error == "" {
			er.Error = resp.Status
		}
		return "", fmt.Errorf("wireguard config: %s", er.Error)
	}
	var cfg struct {
		DiscoKey string `json:"DiscoKey"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return "", fmt.Errorf("decode wireguard config: %w", err)
	}
	if strings.TrimSpace(cfg.DiscoKey) == "" {
		return "", fmt.Errorf("controller did not return a disco key")
	}
	return cfg.DiscoKey, nil
}

// serverEndpoint is the VPN hostname to store in ServerIP.
// -serverHost wins. Otherwise a hostname in -url is used. An IP in -url, or an empty -url, returns empty so the controller IP is kept.
func serverEndpoint(controllerURL, serverHost string) string {
	if strings.TrimSpace(serverHost) != "" {
		return serverHost
	}
	if host, ok := hostnameFromControllerURL(controllerURL); ok {
		return host
	}
	return ""
}

func hostnameFromControllerURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	host := u.Hostname()
	if host == "" {
		return "", false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return "", false
	}
	if !validServerHostname(host) {
		return "", false
	}
	return host, true
}

// applyServerHost replaces the controller IP when endpoint is set.
// An empty endpoint keeps the address the controller returned.
func applyServerHost(cred *credentials, serverHost string) error {
	serverHost = strings.TrimSpace(serverHost)
	if serverHost == "" {
		return nil
	}
	if addr, err := netip.ParseAddr(serverHost); err == nil {
		if !addr.Is4() {
			return fmt.Errorf("server hostname must be an IPv4 address or hostname, not %q", serverHost)
		}
		cred.ServerIP = addr.String()
		return nil
	}
	if !validServerHostname(serverHost) {
		return fmt.Errorf("server hostname must be an IPv4 address or hostname, not %q", serverHost)
	}
	cred.ServerIP = serverHost
	return nil
}

func validServerHostname(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > 253 || strings.Contains(host, "..") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for i, r := range label {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			case r == '-' && i > 0 && i < len(label)-1:
			default:
				return false
			}
		}
	}
	return true
}

func parseAllow(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}, nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.ContainsAny(part, "/:") {
			return nil, fmt.Errorf("allow list accepts IPv4 addresses only, not %q", part)
		}
		addr, err := netip.ParseAddr(part)
		if err != nil || !addr.Is4() {
			return nil, fmt.Errorf("allow list accepts IPv4 addresses only, not %q", part)
		}
		canon := addr.String()
		if _, ok := seen[canon]; ok {
			continue
		}
		seen[canon] = struct{}{}
		out = append(out, canon)
	}
	return out, nil
}

func writeCredentials(dir string, cred credentials) (string, error) {
	name := credentialFileName(cred.Tag, cred.DeviceID)
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("credentials file already exists: %s", path)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	raw, err := json.MarshalIndent(cred, "", "    ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func credentialFileName(tag, deviceID string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		default:
			return '-'
		}
	}, strings.TrimSpace(tag))
	safe = strings.Trim(safe, "-.")
	if safe == "" {
		safe = deviceID
	}
	return safe + ".credentials.json"
}

var executableDir = func() (string, error) {
	return binaryDir()
}

var controllerBase = func(host, port string) string {
	return "https://" + host + ":" + port
}

func resolveControllerBase(raw, host, port string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		host = strings.TrimSpace(host)
		port = strings.TrimSpace(port)
		if host == "" || port == "" {
			return "", fmt.Errorf("controller url, or host and port, is required")
		}
		return controllerBase(host, port), nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("controller url: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return "", fmt.Errorf("controller url must be https://host[:port]")
	}
	if u.User != nil {
		return "", fmt.Errorf("controller url must not include user info")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("controller url must not include a query or fragment")
	}
	if path := strings.Trim(u.EscapedPath(), "/"); path != "" {
		return "", fmt.Errorf("controller url must not include a path")
	}
	return "https://" + u.Host, nil
}

func binaryDir() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Dir(resolved), nil
}

func newWireGuardKey() (privB64, pubB64 string, err error) {
	var priv [32]byte
	if _, err = rand.Read(priv[:]); err != nil {
		return "", "", err
	}
	priv[0] &= 248
	priv[31] &= 127
	priv[31] |= 64
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(priv[:]), base64.StdEncoding.EncodeToString(pub), nil
}
