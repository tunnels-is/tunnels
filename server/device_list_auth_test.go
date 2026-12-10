package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/tunnels-is/tunnels/types"
)

func TestAdminDeviceListAuth(t *testing.T) {
	setupTestDB(t)
	securityReviewLogger()
	prev := Config.Load()
	t.Cleanup(func() { Config.Store(prev) })

	apiKey := strings.Repeat("k", 16)
	okKey := strings.Repeat("c", minSecretLen)
	Config.Store(&types.ServerConfig{
		CookieSigningKey: okKey,
		TwoFactorKey:     okKey,
		AdminAPIKey:      apiKey,
	})

	plain := "device-token-secret"
	tok := &DeviceToken{DT: plain, N: "admin"}
	admin := &User{
		ID:      uuid.New(),
		Email:   "admin",
		IsAdmin: true,
		Tokens:  []*DeviceToken{tok},
	}
	if err := createUser(admin); err != nil {
		t.Fatal(err)
	}
	keep := &types.Device{ID: uuid.New(), Tag: "keep"}
	other := &types.Device{ID: uuid.New(), Tag: "other"}
	if err := createDevice(keep); err != nil {
		t.Fatal(err)
	}
	if err := createDevice(other); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	registerAdminRoutes(mux)

	t.Run("api key", func(t *testing.T) {
		got := postDeviceList(t, mux, apiKey, nil)
		if len(got) != 2 {
			t.Fatalf("devices = %d", len(got))
		}
	})

	t.Run("session", func(t *testing.T) {
		cookie, err := encryptAdminCookie(admin.ID.String(), plain, "192.0.2.1")
		if err != nil {
			t.Fatal(err)
		}
		req := deviceListRequest(t, "")
		req.RemoteAddr = "192.0.2.1:12345"
		req.AddCookie(&http.Cookie{Name: "admin_session", Value: cookie})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("session list: %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("session wins over a wrong key", func(t *testing.T) {
		cookie, err := encryptAdminCookie(admin.ID.String(), plain, "192.0.2.1")
		if err != nil {
			t.Fatal(err)
		}
		req := deviceListRequest(t, "wrong-wrong-wrong")
		req.RemoteAddr = "192.0.2.1:12345"
		req.AddCookie(&http.Cookie{Name: "admin_session", Value: cookie})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("session with wrong key: %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("missing", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, deviceListRequest(t, ""))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("missing auth: %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("wrong key", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, deviceListRequest(t, "wrong-wrong-wrong"))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong key: %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("api key does not delete", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{"DID": keep.ID.String()})
		req := httptest.NewRequest(http.MethodPost, "/ui/device/delete", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-KEY", apiKey)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("delete: %d %s", w.Code, w.Body.String())
		}
		found, err := findDeviceByID(keep.ID)
		if err != nil {
			t.Fatal(err)
		}
		if found == nil {
			t.Fatal("api key deleted a device")
		}
	})
}

func deviceListRequest(t *testing.T, apiKey string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/ui/device/list", strings.NewReader(`{"Limit":10,"Offset":0}`))
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("X-API-KEY", apiKey)
	}
	return req
}

func postDeviceList(t *testing.T, mux *http.ServeMux, apiKey string, cookie *http.Cookie) []*types.Device {
	t.Helper()
	req := deviceListRequest(t, apiKey)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	var got []*types.Device
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}
