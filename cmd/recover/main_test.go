package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"go.etcd.io/bbolt"
	"golang.org/x/crypto/bcrypt"
)

func TestRunRequiresPaths(t *testing.T) {
	if err := run("", ""); err == nil {
		t.Fatal("expected missing paths to fail")
	}
}

func TestRunResetsAdminPassword(t *testing.T) {
	passwordCost = 4
	t.Cleanup(func() { passwordCost = 13 })

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tunnels.db")
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"CookieSigningKey":"0123456789abcdef0123456789abcdef","TwoFactorKey":"abcdef0123456789abcdef0123456789"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	seedAdmin(t, dbPath)

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	err = run(dbPath, configPath)
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	n, _ := r.Read(buf)
	out := string(buf[:n])
	if !containsLine(out, "email=admin") || !containsLinePrefix(out, "password=") {
		t.Fatalf("output = %q", out)
	}
	password := ""
	for _, line := range splitLines(out) {
		if len(line) > len("password=") && line[:len("password=")] == "password=" {
			password = line[len("password="):]
		}
	}

	raw := readUser(t, dbPath)
	var doc struct {
		Password string `json:"Password"`
		APIKey   string `json:"APIKey"`
		Extra    string `json:"Extra"`
		Tokens   []any  `json:"Tokens"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.APIKey != "keep-me" || doc.Extra != "stay" {
		t.Fatalf("record changed: %+v", doc)
	}
	if doc.Tokens == nil || len(doc.Tokens) != 0 {
		t.Fatalf("sessions not cleared: %+v", doc.Tokens)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(doc.Password), []byte(password)); err != nil {
		t.Fatal(err)
	}
}

func TestRunRejectsShortConfigKey(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tunnels.db")
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"CookieSigningKey":"short","TwoFactorKey":"0123456789abcdef0123456789abcdef"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(dbPath, configPath); err == nil {
		t.Fatal("short config key must fail")
	}
}

func seedAdmin(t *testing.T, path string) {
	t.Helper()
	db, err := bbolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	body, _ := json.Marshal(map[string]any{
		"_id":      uuid.New().String(),
		"Email":    "admin",
		"IsAdmin":  true,
		"Password": "old-hash",
		"APIKey":   "keep-me",
		"Extra":    "stay",
		"Tokens":   []map[string]string{{"DT": "session"}},
	})
	if err := db.Update(func(tx *bbolt.Tx) error {
		b, err := tx.CreateBucket([]byte(bucketUsers))
		if err != nil {
			return err
		}
		return b.Put([]byte("admin-id"), body)
	}); err != nil {
		t.Fatal(err)
	}
}

func readUser(t *testing.T, path string) []byte {
	t.Helper()
	db, err := bbolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var raw []byte
	if err := db.View(func(tx *bbolt.Tx) error {
		raw = append([]byte(nil), tx.Bucket([]byte(bucketUsers)).Get([]byte("admin-id"))...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return raw
}

func containsLine(s, want string) bool {
	for _, line := range splitLines(s) {
		if line == want {
			return true
		}
	}
	return false
}

func containsLinePrefix(s, prefix string) bool {
	for _, line := range splitLines(s) {
		if len(line) >= len(prefix) && line[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}
