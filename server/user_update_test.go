package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestHandleClientUserUpdate_APIKeyServerGenerated ...
func TestHandleClientUserUpdate_APIKeyServerGenerated(t *testing.T) {
	setupTestDB(t)
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	u := &User{ID: uuid.New(), Email: "u@example.com", Groups: []uuid.UUID{}, Tokens: []*DeviceToken{}}
	if err := createUser(u); err != nil {
		t.Fatal(err)
	}

	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/client/user/update", strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUser, u))
		w := httptest.NewRecorder()
		handleClientUserUpdate(w, req)
		return w
	}

	w := call(`{"APIKey":"not-a-uuid"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("non-empty APIKey request should regenerate (200), got %d: %s", w.Code, w.Body.String())
	}
	var resp struct{ APIKey string }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.APIKey == "" || resp.APIKey == "not-a-uuid" {
		t.Fatalf("expected a fresh server-generated key, got %q", resp.APIKey)
	}
	if _, err := uuid.Parse(resp.APIKey); err != nil {
		t.Fatalf("server-generated APIKey is not a valid UUID: %q", resp.APIKey)
	}
	stored, err := findUserByID(u.ID)
	if err != nil || stored == nil {
		t.Fatal(err)
	}
	if stored.APIKey == resp.APIKey || !storedSecretIsHash(stored.APIKey) || !secretMatches(stored.APIKey, resp.APIKey) {
		t.Fatalf("database kept the plaintext key: %q", stored.APIKey)
	}

	if w := call(`{"APIKey":""}`); w.Code != http.StatusOK {
		t.Fatalf("empty APIKey should be allowed (clears the key), got %d", w.Code)
	}
}

// TestHandleAdminUserUpdate_OnlyRootGrantsAdmin ...
func TestHandleAdminUserUpdate_OnlyRootGrantsAdmin(t *testing.T) {
	setupTestDB(t)
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	root := &User{ID: uuid.New(), Email: "admin", IsAdmin: true}
	other := &User{ID: uuid.New(), Email: "ops@example.com", IsAdmin: true}
	target := &User{ID: uuid.New(), Email: "user@example.com"}
	for _, u := range []*User{root, other, target} {
		if err := createUser(u); err != nil {
			t.Fatal(err)
		}
	}

	call := func(actor *User, body any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/ui/user/adminupdate", strings.NewReader(string(raw)))
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUser, actor))
		w := httptest.NewRecorder()
		handleAdminUserUpdate(w, req)
		return w
	}

	w := call(other, map[string]any{
		"TargetUserID": target.ID,
		"IsAdmin":      true,
		"Disabled":     true,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("other admin grant: %d %s", w.Code, w.Body.String())
	}
	got, _ := findUserByID(target.ID)
	if got.IsAdmin || got.Disabled {
		t.Fatalf("forbidden update was stored: %+v", got)
	}

	w = call(root, map[string]any{
		"TargetUserID": target.ID,
		"IsAdmin":      true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("root grant: %d %s", w.Code, w.Body.String())
	}
	got, _ = findUserByID(target.ID)
	if !got.IsAdmin {
		t.Fatal("root grant did not stick")
	}

	w = call(root, map[string]any{
		"TargetUserID": root.ID,
		"IsAdmin":      false,
		"Email":        "moved@example.com",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("protect root: %d %s", w.Code, w.Body.String())
	}
	got, _ = findUserByID(root.ID)
	if !got.IsAdmin || got.Email != "admin" {
		t.Fatalf("root account changed: %+v", got)
	}

	w = call(other, map[string]any{
		"TargetUserID": target.ID,
		"Disabled":     true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("ordinary update: %d %s", w.Code, w.Body.String())
	}
	got, _ = findUserByID(target.ID)
	if !got.Disabled || !got.IsAdmin {
		t.Fatalf("ordinary update: %+v", got)
	}
}
