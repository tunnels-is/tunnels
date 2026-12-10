package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tunnels-is/tunnels/types"
	"go.etcd.io/bbolt"
	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
)

const (
	minSecretLen = 32
	bucketUsers  = "users"
	adminEmail   = "admin"
)

var passwordCost = 13

func main() {
	dbPath := flag.String("db", "", "path to tunnels.db")
	configPath := flag.String("config", "", "path to the server config file")
	flag.Parse()

	if err := run(*dbPath, *configPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dbPath, configPath string) error {
	dbPath = strings.TrimSpace(dbPath)
	configPath = strings.TrimSpace(configPath)
	if dbPath == "" || configPath == "" {
		return errors.New("db and config are required")
	}
	if err := loadConfig(configPath); err != nil {
		return err
	}
	if err := checkDBMode(dbPath); err != nil {
		return err
	}

	db, err := bbolt.Open(dbPath, 0o600, &bbolt.Options{Timeout: time.Second})
	if err != nil {
		if errors.Is(err, bbolt.ErrTimeout) {
			return errors.New("database is locked; stop the server and run again")
		}
		return err
	}
	defer db.Close()

	password, err := newPassword()
	if err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), passwordCost)
	if err != nil {
		return err
	}

	email, disabled, err := resetAdminPassword(db, string(hash))
	if err != nil {
		return err
	}
	fmt.Printf("email=%s\npassword=%s\n", email, password)
	if disabled {
		fmt.Fprintln(os.Stderr, "warning: this admin account is disabled")
	}
	return nil
}

func loadConfig(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	cfg := new(types.ServerConfig)
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml":
		err = yaml.Unmarshal(raw, cfg)
	case ".json", "":
		err = json.Unmarshal(raw, cfg)
	default:
		return fmt.Errorf("unsupported config file format: %s", filepath.Ext(path))
	}
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if len(cfg.CookieSigningKey) < minSecretLen {
		return fmt.Errorf("CookieSigningKey must be at least %d characters", minSecretLen)
	}
	if len(cfg.TwoFactorKey) < minSecretLen {
		return fmt.Errorf("TwoFactorKey must be at least %d characters", minSecretLen)
	}
	return nil
}

func checkDBMode(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if mode := st.Mode().Perm(); mode&0o007 != 0 {
		return fmt.Errorf("database %s is world-accessible (mode %o, want 0600)", path, mode)
	}
	return nil
}

type userHead struct {
	Email    string `json:"Email"`
	IsAdmin  bool   `json:"IsAdmin"`
	Disabled bool   `json:"Disabled"`
}

func resetAdminPassword(db *bbolt.DB, hash string) (email string, disabled bool, err error) {
	err = db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(bucketUsers))
		if b == nil {
			return errors.New("users bucket not found")
		}
		key, head, findErr := findAdmin(b)
		if findErr != nil {
			return findErr
		}
		raw := map[string]json.RawMessage{}
		if err := json.Unmarshal(b.Get(key), &raw); err != nil {
			return err
		}
		encodedHash, err := json.Marshal(hash)
		if err != nil {
			return err
		}
		updated, err := json.Marshal(time.Now().UTC())
		if err != nil {
			return err
		}
		raw["Password"] = encodedHash
		raw["Updated"] = updated
		raw["Tokens"] = []byte("[]")
		next, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		if err := b.Put(key, next); err != nil {
			return err
		}
		email = head.Email
		disabled = head.Disabled
		return nil
	})
	return email, disabled, err
}

func findAdmin(b *bbolt.Bucket) (key []byte, head userHead, err error) {
	var admins []userHead
	var adminKey []byte
	walkErr := b.ForEach(func(k, v []byte) error {
		var u userHead
		if err := json.Unmarshal(v, &u); err != nil {
			return err
		}
		if strings.EqualFold(strings.TrimSpace(u.Email), adminEmail) {
			if !u.IsAdmin {
				return fmt.Errorf("user %q exists but is not an admin", u.Email)
			}
			key = append([]byte(nil), k...)
			head = u
			return errFound
		}
		if u.IsAdmin {
			admins = append(admins, u)
			adminKey = append([]byte(nil), k...)
		}
		return nil
	})
	if errors.Is(walkErr, errFound) {
		return key, head, nil
	}
	if walkErr != nil {
		return nil, userHead{}, walkErr
	}
	if len(admins) == 1 {
		v := b.Get(adminKey)
		if err := json.Unmarshal(v, &head); err != nil {
			return nil, userHead{}, err
		}
		return adminKey, head, nil
	}
	if len(admins) == 0 {
		return nil, userHead{}, errors.New("no admin user in the database")
	}
	names := make([]string, len(admins))
	for i, u := range admins {
		names[i] = u.Email
	}
	return nil, userHead{}, fmt.Errorf("several admin users and none is %q: %s", adminEmail, strings.Join(names, ", "))
}

var errFound = errors.New("found")

func newPassword() (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	b := make([]byte, 16)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b), nil
}
