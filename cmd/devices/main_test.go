package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/tunnels-is/tunnels/types"
)

func TestRunRequiresURLAndAPIKey(t *testing.T) {
	if err := run("", "https://api.tunnels.is", nil, nil); err == nil {
		t.Fatal("missing api key should fail")
	}
	if err := run("secret", "", nil, nil); err == nil {
		t.Fatal("missing url should fail")
	}
}

func TestResolveControllerBase(t *testing.T) {
	got, err := resolveControllerBase("https://tunnels.cln.is/")
	if err != nil || got != "https://tunnels.cln.is" {
		t.Fatalf("url base = %q %v", got, err)
	}
	got, err = resolveControllerBase("https://tunnels.cln.is:8443")
	if err != nil || got != "https://tunnels.cln.is:8443" {
		t.Fatalf("url with port = %q %v", got, err)
	}
	for _, raw := range []string{"http://tunnels.cln.is", "https://user:pass@tunnels.cln.is", "https://tunnels.cln.is/admin", "https://tunnels.cln.is?x=1", ""} {
		if _, err := resolveControllerBase(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestListDevicesPagesWithAdminAPIKey(t *testing.T) {
	first := &types.Device{ID: uuid.New(), Tag: "a"}
	second := &types.Device{ID: uuid.New(), Tag: "b"}
	var calls int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ui/device/list" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if r.Header.Get("X-API-KEY") != "admin-key" {
			t.Fatalf("api key = %q", r.Header.Get("X-API-KEY"))
		}
		var body struct {
			Limit  int
			Offset int
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Limit != 1 {
			t.Fatalf("limit = %d", body.Limit)
		}
		calls++
		var page []*types.Device
		switch body.Offset {
		case 0:
			page = []*types.Device{first}
		case 1:
			page = []*types.Device{second}
		default:
			page = []*types.Device{}
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer srv.Close()

	got, err := listDevices(srv.Client(), srv.URL, "admin-key", 1)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d", calls)
	}
	if len(got) != 2 || got[0].Tag != "a" || got[1].Tag != "b" {
		t.Fatalf("devices = %+v", got)
	}
}

func TestRunPrintsDevices(t *testing.T) {
	id := uuid.New()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]*types.Device{{ID: id, Tag: "iot-01", WireGuardIP: "10.0.0.8"}})
	}))
	defer srv.Close()

	var buf strings.Builder
	if err := run("admin-key", srv.URL, srv.Client(), &buf); err != nil {
		t.Fatal(err)
	}
	var got []*types.Device
	if err := json.Unmarshal([]byte(buf.String()), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != id || got[0].Tag != "iot-01" || got[0].WireGuardIP != "10.0.0.8" {
		t.Fatalf("printed = %s", buf.String())
	}
}

func TestListDevicesControllerError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"Error":"Unauthorized"}`))
	}))
	defer srv.Close()
	_, err := listDevices(srv.Client(), srv.URL, "nope", 10)
	if err == nil || !strings.Contains(err.Error(), "Unauthorized") {
		t.Fatal(err)
	}
}
