package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	keyringService      = "xteink-cli"
	keyringAccount      = "credentials"
	keyringRelayAccount = "relay-credentials"

	managedCredFilename      = "xteink-credentials.json"
	managedRelayCredFilename = "xteink-relay-credentials.json"
)

// ErrSecureStorageUnavailable is returned when neither an OS keyring nor a managed
// secret store is available. xteink-cli fails closed rather than writing plaintext files.
var ErrSecureStorageUnavailable = errors.New(
	"no OS keyring or managed secret store available; refusing to store credentials in plaintext " +
		"(configure a system keyring, systemd CREDENTIALS_DIRECTORY, or XTEINK_SECRET_DIR)",
)

// KeyringBackend abstracts OS keyring operations for testing without touching the host keychain.
type KeyringBackend interface {
	Get(service, user string) (string, error)
	Set(service, user, secret string) error
	Delete(service, user string) error
}

type osKeyring struct{}

func (osKeyring) Get(service, user string) (string, error) {
	return keyring.Get(service, user)
}

func (osKeyring) Set(service, user, secret string) error {
	return keyring.Set(service, user, secret)
}

func (osKeyring) Delete(service, user string) error {
	return keyring.Delete(service, user)
}

// Credentials holds XT-Cloud session tokens (and optionally remembered login password).
type Credentials struct {
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Username     string `json:"username,omitempty"`
	Password     string `json:"password,omitempty"`
	Region       string `json:"region,omitempty"`
	Backend      string `json:"-"` // "env", "keyring", or "managed-secret"
}

// RelayCredentials holds the scoped relay token (and optional Cloudflare Access service token)
// used by headless assistants talking to a self-hosted relay or Cloudflare Worker.
type RelayCredentials struct {
	RelayURL           string `json:"relay_url,omitempty"`
	RelayToken         string `json:"relay_token,omitempty"`
	CFAccessClientID   string `json:"cf_access_client_id,omitempty"`
	CFAccessClientSec  string `json:"cf_access_client_secret,omitempty"`
	Backend            string `json:"-"`
}

// JWTClaims captures standard JWT fields decoded without verifying server signature.
type JWTClaims struct {
	Subject   string `json:"sub,omitempty"`
	Type      string `json:"type,omitempty"`
	IssuedAt  int64  `json:"iat,omitempty"`
	ExpiresAt int64  `json:"exp,omitempty"`
}

// ExpiresTime returns the expiration timestamp if present.
func (c *JWTClaims) ExpiresTime() time.Time {
	if c == nil || c.ExpiresAt <= 0 {
		return time.Time{}
	}
	return time.Unix(c.ExpiresAt, 0).UTC()
}

// IsExpired reports whether the JWT is expired (or within skew of expiring).
func (c *JWTClaims) IsExpired(skew time.Duration) bool {
	exp := c.ExpiresTime()
	if exp.IsZero() {
		return false
	}
	return time.Now().UTC().Add(skew).After(exp)
}

// DecodeJWTClaims extracts payload claims from a JWT string.
func DecodeJWTClaims(token string) (*JWTClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil, errors.New("token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode jwt payload: %w", err)
	}
	var claims JWTClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("parse jwt payload: %w", err)
	}
	return &claims, nil
}

// Store abstracts fail-closed secure credential storage:
// 1. Environment variables (injected by a secret manager / container runtime)
// 2. Managed secret directory (systemd CREDENTIALS_DIRECTORY or XTEINK_SECRET_DIR)
// 3. OS Keyring (macOS Keychain, Secret Service, Windows Credential Manager)
// Never falls back to writing plaintext files into ~/.config.
type Store struct {
	DisableKeyring bool
	Keyring        KeyringBackend
	ManagedDir     string // optional override for CREDENTIALS_DIRECTORY / XTEINK_SECRET_DIR
}

// NewStore returns the default fail-closed credential store.
func NewStore() *Store {
	disable := strings.EqualFold(os.Getenv("XTEINK_NO_KEYRING"), "1") ||
		strings.EqualFold(os.Getenv("XTEINK_NO_KEYRING"), "true")
	return &Store{
		DisableKeyring: disable,
		Keyring:        osKeyring{},
	}
}

func (s *Store) keyringBackend() KeyringBackend {
	if s.Keyring != nil {
		return s.Keyring
	}
	return osKeyring{}
}

func (s *Store) managedSecretDir() string {
	if d := strings.TrimSpace(s.ManagedDir); d != "" {
		return d
	}
	if d := strings.TrimSpace(os.Getenv("XTEINK_SECRET_DIR")); d != "" {
		return d
	}
	return strings.TrimSpace(os.Getenv("CREDENTIALS_DIRECTORY"))
}

// Load retrieves XT-Cloud credentials from env vars, managed secret store, or OS keyring.
func (s *Store) Load() (*Credentials, error) {
	if tok := strings.TrimSpace(os.Getenv("XTEINK_TOKEN")); tok != "" {
		return &Credentials{
			AccessToken: tok,
			Region:      strings.TrimSpace(os.Getenv("XTEINK_REGION")),
			Backend:     "env",
		}, nil
	}
	if tok := strings.TrimSpace(os.Getenv("XT_TOKEN")); tok != "" {
		return &Credentials{
			AccessToken: tok,
			Region:      strings.TrimSpace(os.Getenv("XTEINK_REGION")),
			Backend:     "env",
		}, nil
	}

	if dir := s.managedSecretDir(); dir != "" {
		creds, err := loadManagedCredentials(filepath.Join(dir, managedCredFilename))
		if err != nil {
			return nil, err
		}
		if creds != nil {
			return creds, nil
		}
	}

	if !s.DisableKeyring {
		raw, err := s.keyringBackend().Get(keyringService, keyringAccount)
		if err == nil && strings.TrimSpace(raw) != "" {
			var creds Credentials
			if uErr := json.Unmarshal([]byte(raw), &creds); uErr == nil && creds.AccessToken != "" {
				creds.Backend = "keyring"
				return &creds, nil
			}
		}
	}

	return nil, nil
}

// Save stores XT-Cloud credentials strictly in the OS keyring or a configured managed secret directory.
// If neither is available, Save fails closed with ErrSecureStorageUnavailable (no plaintext fallback).
func (s *Store) Save(creds *Credentials) (string, error) {
	if creds == nil || strings.TrimSpace(creds.AccessToken) == "" {
		return "", errors.New("cannot save empty credentials")
	}
	raw, err := json.Marshal(creds)
	if err != nil {
		return "", fmt.Errorf("marshal credentials: %w", err)
	}

	var keyringErr error
	if !s.DisableKeyring {
		if err := s.keyringBackend().Set(keyringService, keyringAccount, string(raw)); err == nil {
			creds.Backend = "keyring"
			return "keyring", nil
		} else {
			keyringErr = err
		}
	}

	if dir := s.managedSecretDir(); dir != "" {
		if err := writeManagedSecret(dir, managedCredFilename, raw); err == nil {
			creds.Backend = "managed-secret"
			return "managed-secret", nil
		} else {
			return "", fmt.Errorf("%w: managed secret store write failed: %v", ErrSecureStorageUnavailable, err)
		}
	}

	if keyringErr != nil {
		return "", fmt.Errorf("%w (keyring error: %v)", ErrSecureStorageUnavailable, keyringErr)
	}
	return "", ErrSecureStorageUnavailable
}

// Clear removes stored XT-Cloud credentials from keyring and managed secret store (if writable).
func (s *Store) Clear() error {
	if !s.DisableKeyring {
		err := s.keyringBackend().Delete(keyringService, keyringAccount)
		if err != nil && !errors.Is(err, keyring.ErrNotFound) {
			// Continue clearing managed secret store if present.
		}
	}
	if dir := s.managedSecretDir(); dir != "" {
		p := filepath.Join(dir, managedCredFilename)
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			// Read-only systemd credential mounts are managed externally; ignore permission errors.
			if !errors.Is(err, os.ErrPermission) {
				return fmt.Errorf("remove managed credentials: %w", err)
			}
		}
	}
	return nil
}

// LoadRelay loads scoped relay credentials from env vars, managed secret store, or OS keyring.
func (s *Store) LoadRelay() (*RelayCredentials, error) {
	if tok := strings.TrimSpace(os.Getenv("XTEINK_RELAY_TOKEN")); tok != "" {
		return &RelayCredentials{
			RelayURL:          strings.TrimSpace(os.Getenv("XTEINK_RELAY_URL")),
			RelayToken:        tok,
			CFAccessClientID:  strings.TrimSpace(os.Getenv("XTEINK_CF_ACCESS_CLIENT_ID")),
			CFAccessClientSec: strings.TrimSpace(os.Getenv("XTEINK_CF_ACCESS_CLIENT_SECRET")),
			Backend:           "env",
		}, nil
	}

	if dir := s.managedSecretDir(); dir != "" {
		p := filepath.Join(dir, managedRelayCredFilename)
		data, err := os.ReadFile(p)
		if err == nil {
			var rc RelayCredentials
			if uErr := json.Unmarshal(data, &rc); uErr != nil {
				return nil, fmt.Errorf("parse managed relay credentials: %w", uErr)
			}
			if rc.RelayToken != "" {
				rc.Backend = "managed-secret"
				applyCFEnvFallback(&rc)
				return &rc, nil
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read managed relay credentials: %w", err)
		}
	}

	if !s.DisableKeyring {
		raw, err := s.keyringBackend().Get(keyringService, keyringRelayAccount)
		if err == nil && strings.TrimSpace(raw) != "" {
			var rc RelayCredentials
			if uErr := json.Unmarshal([]byte(raw), &rc); uErr == nil && rc.RelayToken != "" {
				rc.Backend = "keyring"
				applyCFEnvFallback(&rc)
				return &rc, nil
			}
		}
	}
	return nil, nil
}

// SaveRelay stores scoped relay credentials strictly in OS keyring or managed secret store.
func (s *Store) SaveRelay(rc *RelayCredentials) (string, error) {
	if rc == nil || strings.TrimSpace(rc.RelayToken) == "" {
		return "", errors.New("cannot save empty relay token")
	}
	raw, err := json.Marshal(rc)
	if err != nil {
		return "", fmt.Errorf("marshal relay credentials: %w", err)
	}

	var keyringErr error
	if !s.DisableKeyring {
		if err := s.keyringBackend().Set(keyringService, keyringRelayAccount, string(raw)); err == nil {
			rc.Backend = "keyring"
			return "keyring", nil
		} else {
			keyringErr = err
		}
	}

	if dir := s.managedSecretDir(); dir != "" {
		if err := writeManagedSecret(dir, managedRelayCredFilename, raw); err == nil {
			rc.Backend = "managed-secret"
			return "managed-secret", nil
		} else {
			return "", fmt.Errorf("%w: managed secret store write failed: %v", ErrSecureStorageUnavailable, err)
		}
	}

	if keyringErr != nil {
		return "", fmt.Errorf("%w (keyring error: %v)", ErrSecureStorageUnavailable, keyringErr)
	}
	return "", ErrSecureStorageUnavailable
}

// ClearRelay removes stored scoped relay credentials.
func (s *Store) ClearRelay() error {
	if !s.DisableKeyring {
		err := s.keyringBackend().Delete(keyringService, keyringRelayAccount)
		if err != nil && !errors.Is(err, keyring.ErrNotFound) {
			// Best effort; continue clearing managed secret dir.
		}
	}
	if dir := s.managedSecretDir(); dir != "" {
		p := filepath.Join(dir, managedRelayCredFilename)
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("remove managed relay credentials: %w", err)
		}
	}
	return nil
}

func loadManagedCredentials(path string) (*Credentials, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read managed credentials: %w", err)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, nil
	}
	// Support either JSON Credentials struct or a raw JWT string mounted via systemd-creds.
	if strings.HasPrefix(trimmed, "{") {
		var creds Credentials
		if err := json.Unmarshal([]byte(trimmed), &creds); err != nil {
			return nil, fmt.Errorf("parse managed credentials: %w", err)
		}
		if creds.AccessToken == "" {
			return nil, nil
		}
		creds.Backend = "managed-secret"
		return &creds, nil
	}
	return &Credentials{
		AccessToken: trimmed,
		Region:      strings.TrimSpace(os.Getenv("XTEINK_REGION")),
		Backend:     "managed-secret",
	}, nil
}

func writeManagedSecret(dir, filename string, data []byte) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	path := filepath.Join(dir, filename)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func applyCFEnvFallback(rc *RelayCredentials) {
	if rc.CFAccessClientID == "" {
		rc.CFAccessClientID = strings.TrimSpace(os.Getenv("XTEINK_CF_ACCESS_CLIENT_ID"))
	}
	if rc.CFAccessClientSec == "" {
		rc.CFAccessClientSec = strings.TrimSpace(os.Getenv("XTEINK_CF_ACCESS_CLIENT_SECRET"))
	}
}
