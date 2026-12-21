package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCreateDeviceWritesCredentialsWithoutAPIKey(t *testing.T) {
	userID := uuid.New()
	serverID := uuid.New()
	deviceID := uuid.New()
	var gotKey, gotUID string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Device-Token")
		gotUID = r.Header.Get("X-UID")
		var req createRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Device["WireGuardKey"] == "" || req.Device["Tag"] != "iot-01" {
			t.Fatalf("request device = %#v", req.Device)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(createResponse{
			Device: &createdDevice{
				ID:          deviceID,
				Tag:         "iot-01",
				UserID:      userID,
				ServerID:    serverID,
				WireGuardIP: "10.0.0.8",
			},
			ServerPubKey: "c2VydmVyLXB1YmxpYy1rZXktc2VydmVyLXB1YmxpYy1rZXk=",
			ServerPort:   "51820",
			ServerIP:     "203.0.113.10",
			ServerSubnet: "10.0.0.0/24",
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	cred, err := createDevice(srv.Client(), srv.URL+"/client/device/create", "user-api-key", userID.String(), serverID.String(), "iot-01")
	if err != nil {
		t.Fatal(err)
	}
	if gotKey != "user-api-key" || gotUID != userID.String() {
		t.Fatalf("auth headers key=%q uid=%q", gotKey, gotUID)
	}
	if cred.DeviceID != deviceID.String() || cred.WireGuardIP != "10.0.0.8" || cred.WireGuardPrivKey == "" {
		t.Fatalf("credentials = %+v", cred)
	}
	path, err := writeCredentials(dir, cred)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "iot-01.credentials.json" || filepath.Dir(path) != dir {
		t.Fatalf("path = %s", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "user-api-key") {
		t.Fatal("credentials file contains the user API key")
	}
}

func TestCreateDeviceControllerError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"Error":"Unauthorized"}`))
	}))
	defer srv.Close()
	_, err := createDevice(srv.Client(), srv.URL, "k", uuid.NewString(), uuid.NewString(), "t")
	if err == nil || !strings.Contains(err.Error(), "Unauthorized") {
		t.Fatal(err)
	}
}

func TestRunRequiresFields(t *testing.T) {
	if err := run("", "", "", "", "", "", "", "", "", nil); err == nil {
		t.Fatal("expected missing fields to fail")
	}
}

func TestResolveControllerBase(t *testing.T) {
	got, err := resolveControllerBase("", "api.tunnels.is", "443")
	if err != nil || got != "https://api.tunnels.is:443" {
		t.Fatalf("host/port base = %q %v", got, err)
	}
	got, err = resolveControllerBase("https://tunnels.cln.is/", "ignored", "9")
	if err != nil || got != "https://tunnels.cln.is" {
		t.Fatalf("url base = %q %v", got, err)
	}
	got, err = resolveControllerBase("https://tunnels.cln.is:8443", "", "")
	if err != nil || got != "https://tunnels.cln.is:8443" {
		t.Fatalf("url with port = %q %v", got, err)
	}
	for _, raw := range []string{"http://tunnels.cln.is", "https://user:pass@tunnels.cln.is", "https://tunnels.cln.is/admin", "https://tunnels.cln.is?x=1"} {
		if _, err := resolveControllerBase(raw, "api.tunnels.is", "443"); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	if _, err := resolveControllerBase("", "", ""); err == nil {
		t.Fatal("empty controller must fail")
	}
}

func TestServerEndpointFromURL(t *testing.T) {
	if got := serverEndpoint("https://vpn.example.com", ""); got != "vpn.example.com" {
		t.Fatalf("hostname = %q", got)
	}
	if got := serverEndpoint("https://vpn.example.com:8443/ ", ""); got != "vpn.example.com" {
		t.Fatalf("host with port = %q", got)
	}
	if got := serverEndpoint("https://203.0.113.50", ""); got != "" {
		t.Fatalf("ip url should keep controller address, got %q", got)
	}
	if got := serverEndpoint("", ""); got != "" {
		t.Fatalf("empty url = %q", got)
	}
	if got := serverEndpoint("https://vpn.example.com", "other.example.com"); got != "other.example.com" {
		t.Fatalf("serverHost should win, got %q", got)
	}
}

func TestApplyServerHost(t *testing.T) {
	cred := credentials{ServerIP: "203.0.113.10"}
	if err := applyServerHost(&cred, ""); err != nil || cred.ServerIP != "203.0.113.10" {
		t.Fatalf("empty host changed server IP to %q (%v)", cred.ServerIP, err)
	}
	if err := applyServerHost(&cred, "vpn.example.com"); err != nil || cred.ServerIP != "vpn.example.com" {
		t.Fatalf("hostname = %q (%v)", cred.ServerIP, err)
	}
	if err := applyServerHost(&cred, "198.51.100.20"); err != nil || cred.ServerIP != "198.51.100.20" {
		t.Fatalf("ipv4 = %q (%v)", cred.ServerIP, err)
	}
	if err := applyServerHost(&cred, "2001:db8::1"); err == nil {
		t.Fatal("ipv6 should be rejected")
	}
	if err := applyServerHost(&cred, "not a host"); err == nil {
		t.Fatal("invalid hostname should be rejected")
	}
}

func TestProvisionWritesServerHost(t *testing.T) {
	userID := uuid.New()
	serverID := uuid.New()
	deviceID := uuid.New()
	disco := "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	mux := http.NewServeMux()
	mux.HandleFunc("/client/device/create", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(createResponse{
			Device: &createdDevice{
				ID:          deviceID,
				UserID:      userID,
				ServerID:    serverID,
				WireGuardIP: "10.0.0.8",
			},
			ServerPubKey: "c2VydmVyLXB1YmxpYy1rZXktc2VydmVyLXB1YmxpYy1rZXk=",
			ServerPort:   "51820",
			ServerIP:     "203.0.113.10",
			ServerSubnet: "10.0.0.0/24",
		})
	})
	mux.HandleFunc("/client/wg/config", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"DiscoKey":"` + disco + `"}`))
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	origDir := executableDir
	origBase := controllerBase
	executableDir = func() (string, error) { return dir, nil }
	controllerBase = func(string, string) string { return srv.URL }
	t.Cleanup(func() {
		executableDir = origDir
		controllerBase = origBase
	})

	if err := run("user-api-key", userID.String(), serverID.String(), "iot-01", "ignored", "443", "", "", "vpn.example.com", srv.Client()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "iot-01.credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cred credentials
	if err := json.Unmarshal(raw, &cred); err != nil {
		t.Fatal(err)
	}
	if cred.ServerIP != "vpn.example.com" {
		t.Fatalf("server IP = %q", cred.ServerIP)
	}
}

func TestParseAllow(t *testing.T) {
	got, err := parseAllow("10.0.1.4, 10.0.1.3,10.0.1.4")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "10.0.1.4,10.0.1.3" {
		t.Fatalf("allow = %#v", got)
	}
	if _, err := parseAllow("10.0.1.4:80"); err == nil {
		t.Fatal("port should be rejected")
	}
	if _, err := parseAllow("10.0.0.0/24"); err == nil {
		t.Fatal("prefix should be rejected")
	}
}

func TestProvisionSavesDiscoAndAllowList(t *testing.T) {
	userID := uuid.New()
	serverID := uuid.New()
	deviceID := uuid.New()
	disco := "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	mux := http.NewServeMux()
	mux.HandleFunc("/client/device/create", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(createResponse{
			Device: &createdDevice{
				ID:          deviceID,
				UserID:      userID,
				ServerID:    serverID,
				WireGuardIP: "10.0.0.8",
			},
			ServerPubKey: "c2VydmVyLXB1YmxpYy1rZXktc2VydmVyLXB1YmxpYy1rZXk=",
			ServerPort:   "51820",
			ServerIP:     "203.0.113.10",
			ServerSubnet: "10.0.0.0/24",
		})
	})
	mux.HandleFunc("/client/wg/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Device-Token") != "user-api-key" {
			t.Fatalf("config auth = %q", r.Header.Get("X-Device-Token"))
		}
		_, _ = w.Write([]byte(`{"DiscoKey":"` + disco + `"}`))
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	origDir := executableDir
	origBase := controllerBase
	executableDir = func() (string, error) { return dir, nil }
	controllerBase = func(string, string) string { return srv.URL }
	t.Cleanup(func() {
		executableDir = origDir
		controllerBase = origBase
	})

	if err := run("user-api-key", userID.String(), serverID.String(), "iot-01", "ignored", "443", "", "10.0.1.4,10.0.1.3", "", srv.Client()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "iot-01.credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cred credentials
	if err := json.Unmarshal(raw, &cred); err != nil {
		t.Fatal(err)
	}
	if cred.DiscoKey != disco {
		t.Fatalf("disco = %q", cred.DiscoKey)
	}
	if cred.ServerIP != "203.0.113.10" {
		t.Fatalf("server IP = %q", cred.ServerIP)
	}
	if strings.Join(cred.Allow, ",") != "10.0.1.4,10.0.1.3" {
		t.Fatalf("allow = %#v", cred.Allow)
	}
	if strings.Contains(string(raw), "user-api-key") {
		t.Fatal("credentials file contains the user API key")
	}
}
