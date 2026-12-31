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

	"github.com/ewijaya/xteink-cli/internal/config"
	"github.com/zalando/go-keyring"
)

const (
	keyringService = "xteink-cli"
	keyringAccount = "credentials"
)

// Credentials holds secret tokens (and optionally remembered login password).
type Credentials struct {
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Username     string `json:"username,omitempty"`
	Password     string `json:"password,omitempty"`
	Region       string `json:"region,omitempty"`
	Backend      string `json:"-"` // "env", "keyring", or "file"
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

// Store abstracts credential storage (OS Keychain with 0600 file fallback).
type Store struct {
	DisableKeyring bool
}

// NewStore returns the default credential store.
func NewStore() *Store {
	disable := strings.EqualFold(os.Getenv("XTEINK_NO_KEYRING"), "1") ||
		strings.EqualFold(os.Getenv("XTEINK_NO_KEYRING"), "true")
	return &Store{DisableKeyring: disable}
}

// Load retrieves credentials from env vars first, then OS keychain, then 0600 file fallback.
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

	if !s.DisableKeyring {
		raw, err := keyring.Get(keyringService, keyringAccount)
		if err == nil && strings.TrimSpace(raw) != "" {
			var creds Credentials
			if uErr := json.Unmarshal([]byte(raw), &creds); uErr == nil && creds.AccessToken != "" {
				creds.Backend = "keyring"
				return &creds, nil
			}
		}
	}

	path, err := credentialsFilePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read credentials file: %w", err)
	}
	var creds Credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, fmt.Errorf("parse credentials file: %w", err)
	}
	if creds.AccessToken == "" {
		return nil, nil
	}
	creds.Backend = "file"
	return &creds, nil
}

// Save stores credentials in the OS keyring, falling back to a 0600 file if keyring is unavailable.
// Returns the backend used ("keyring" or "file").
func (s *Store) Save(creds *Credentials) (string, error) {
	if creds == nil || strings.TrimSpace(creds.AccessToken) == "" {
		return "", errors.New("cannot save empty credentials")
	}
	raw, err := json.Marshal(creds)
	if err != nil {
		return "", fmt.Errorf("marshal credentials: %w", err)
	}

	if !s.DisableKeyring {
		if err := keyring.Set(keyringService, keyringAccount, string(raw)); err == nil {
			// Remove stale fallback file if keychain succeeded.
			if p, pErr := credentialsFilePath(); pErr == nil {
				_ = os.Remove(p)
			}
			creds.Backend = "keyring"
			return "keyring", nil
		}
	}

	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create config dir: %w", err)
	}
	path := filepath.Join(dir, "credentials.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return "", fmt.Errorf("write credentials file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("commit credentials file: %w", err)
	}
	creds.Backend = "file"
	return "file", nil
}

// Clear removes stored credentials from both keyring and fallback file.
func (s *Store) Clear() error {
	if !s.DisableKeyring {
		err := keyring.Delete(keyringService, keyringAccount)
		if err != nil && !errors.Is(err, keyring.ErrNotFound) {
			// Non-fatal; continue clearing fallback file.
		}
	}
	path, err := credentialsFilePath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove credentials file: %w", err)
	}
	return nil
}

func credentialsFilePath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "credentials.json"), nil
}
