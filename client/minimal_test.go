package client

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func testMinimalCredentials() MinimalCredentials {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	return MinimalCredentials{
		UserID:           uuid.NewString(),
		DeviceID:         uuid.NewString(),
		ServerID:         uuid.NewString(),
		Tag:              "iot-01",
		WireGuardPrivKey: key,
		WireGuardPubKey:  key,
		WireGuardIP:      "10.0.0.8",
		ServerPubKey:     key,
		ServerIP:         "203.0.113.10",
		ServerPort:       "51820",
		ServerSubnet:     "10.0.0.0/24",
		DiscoKey:         key,
		Allow:            []string{"10.0.1.4", "10.0.1.3"},
	}
}

func TestMinimalCredentialsValidate(t *testing.T) {
	if err := testMinimalCredentials().validate(); err != nil {
		t.Fatal(err)
	}
	cred := testMinimalCredentials()
	cred.Allow = []string{"10.0.1.4:80"}
	if err := cred.validate(); err == nil {
		t.Fatal("port should be rejected")
	}
	cred = testMinimalCredentials()
	cred.DiscoKey = ""
	if err := cred.validate(); err == nil || !strings.Contains(err.Error(), "disco") {
		t.Fatal(err)
	}
}

func TestMinimalConfigDisablesDNSAndDebug(t *testing.T) {
	cfg := minimalConfig()
	if !cfg.ErrorLogging || !cfg.InfoLogging || !cfg.ConsoleLogging || !cfg.ConsoleLogOnly || !cfg.DisableDNS {
		t.Fatalf("config = %+v", cfg)
	}
	if cfg.DebugLogging {
		t.Fatal("debug logging is enabled")
	}
}
