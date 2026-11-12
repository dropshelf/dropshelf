package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
)

// Credentials are one instance's sign-in. A personal access token (PAT) has no refresh token and no
// expiry the CLI knows of.
type Credentials struct {
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitempty"`
	PAT          bool      `json:"pat,omitempty"`
}

// CredStore keeps sign-ins by instance URL. Get answers nil, nil when there is none.
type CredStore interface {
	Get(instance string) (*Credentials, error)
	Put(instance string, c *Credentials) error
	Delete(instance string) error
}

// keyringService is the OS keychain service the CLI's sign-ins are kept under.
const keyringService = "dropshelf"

// KeyringStore keeps each instance's sign-in in the OS keychain, account the instance URL.
type KeyringStore struct{}

func (KeyringStore) Get(instance string) (*Credentials, error) {
	s, err := keyring.Get(keyringService, instance)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c Credentials
	if err := json.Unmarshal([]byte(s), &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (KeyringStore) Put(instance string, c *Credentials) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return keyring.Set(keyringService, instance, string(b))
}

func (KeyringStore) Delete(instance string) error {
	err := keyring.Delete(keyringService, instance)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// FileStore keeps every instance's sign-in in one JSON file, readable by its owner alone (0600).
type FileStore struct {
	Path string
	mu   sync.Mutex
}

func (f *FileStore) read() (map[string]*Credentials, error) {
	all := map[string]*Credentials{}
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	return all, nil
}

func (f *FileStore) write(all map[string]*Credentials) error {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.Path)
}

func (f *FileStore) Get(instance string) (*Credentials, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.read()
	if err != nil {
		return nil, err
	}
	return all[instance], nil
}

func (f *FileStore) Put(instance string, c *Credentials) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.read()
	if err != nil {
		return err
	}
	all[instance] = c
	return f.write(all)
}

func (f *FileStore) Delete(instance string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.read()
	if err != nil {
		return err
	}
	delete(all, instance)
	return f.write(all)
}

// DefaultCredStore is the OS keychain when one answers, else the credentials file under the
// configuration directory (section 7.2).
func DefaultCredStore(getenv func(string) string) CredStore {
	if _, err := keyring.Get(keyringService, "probe"); err == nil || errors.Is(err, keyring.ErrNotFound) {
		return KeyringStore{}
	}
	return &FileStore{Path: filepath.Join(configDir(getenv), "credentials.json")}
}
