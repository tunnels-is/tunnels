package main

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/tunnels-is/tunnels/types"
)

func TestValidateDefaultSubnet(t *testing.T) {
	ok := []string{defaultWGSubnet, "10.0.0.0/16", "10.42.0.0/24", "192.168.1.0/24"}
	for _, cidr := range ok {
		if err := validateDefaultSubnet(cidr); err != nil {
			t.Errorf("validateDefaultSubnet(%q) = %v", cidr, err)
		}
	}
	bad := []string{"", "10.0.0.1/16", "10.0.0.0/7", "fd00::/64", " 10.0.0.0/22", "not-a-cidr"}
	for _, cidr := range bad {
		if err := validateDefaultSubnet(cidr); err == nil {
			t.Errorf("validateDefaultSubnet(%q) accepted", cidr)
		}
	}
}

func TestInitializeDefaultServer_RejectsInvalidSubnet(t *testing.T) {
	setupTestDB(t)
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if err := initializeDefaultServer("10.0.0.1/16", true); err == nil {
		t.Fatal("host bits in -subnet must fail")
	}
	servers, err := findAllServers(10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 0 {
		t.Fatalf("invalid -subnet created %d servers", len(servers))
	}
}

func TestInitializeDefaultServer_KeepsExistingSubnet(t *testing.T) {
	setupTestDB(t)
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	existing := &types.Server{
		ID:              uuid.New(),
		Tag:             "tunnels",
		WireGuardSubnet: "10.8.0.0/16",
		Groups:          []uuid.UUID{},
	}
	if err := createServer(existing); err != nil {
		t.Fatal(err)
	}
	if err := initializeDefaultServer("10.9.0.0/16", true); err != nil {
		t.Fatal(err)
	}
	servers, err := findAllServers(10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].WireGuardSubnet != "10.8.0.0/16" {
		t.Fatalf("existing subnet changed: %+v", servers)
	}
}

func TestInitializeDefaultServer_UsesRequestedSubnet(t *testing.T) {
	if discoverInternetIface() == "" {
		t.Skip("no default-route interface")
	}
	setupTestDB(t)
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	prevCfg := Config.Load()
	prevWG := WGConfig.Load()
	prevPath := wgConfigPath
	t.Cleanup(func() {
		Config.Store(prevCfg)
		WGConfig.Store(prevWG)
		wgConfigPath = prevPath
	})

	dir := t.TempDir()
	wgConfigPath = filepath.Join(dir, "wg-config.json")
	if err := writeWGConfig(false); err != nil {
		t.Fatal(err)
	}
	Config.Store(&types.ServerConfig{APIIP: "203.0.113.10", APIPort: "443"})

	const want = "10.50.0.0/22"
	if err := initializeDefaultServer(want, true); err != nil {
		t.Fatal(err)
	}
	servers, err := findAllServers(10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].WireGuardSubnet != want || servers[0].Tag != "tunnels" {
		t.Fatalf("created server = %+v", servers)
	}
	if err := initializeDefaultServer(defaultWGSubnet, true); err != nil {
		t.Fatal(err)
	}
	servers, err = findAllServers(10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].WireGuardSubnet != want {
		t.Fatalf("second create overwrote subnet: %+v", servers)
	}
}
