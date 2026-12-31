package relay

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ewijaya/xteink-cli/internal/config"
)

const (
	TokenPrefix = "xtr_"

	ScopeSend      = "send"
	ScopeTasksRead = "tasks:read"
)

var (
	ErrTokenInvalid = errors.New("invalid relay token")
	ErrTokenRevoked = errors.New("relay token has been revoked")
	ErrTokenExpired = errors.New("relay token has expired")
)

// TokenRecord stores ONLY the SHA-256 hash and non-secret metadata of a scoped relay token.
// Raw tokens are never persisted to disk.
type TokenRecord struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	SHA256    string    `json:"sha256"`
	DeviceID  string    `json:"device_id"`
	Scopes    []string  `json:"scopes"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	RevokedAt time.Time `json:"revoked_at,omitempty"`
}

// Status returns "revoked", "expired", or "active" relative to now.
func (r TokenRecord) Status(now time.Time) string {
	if !r.RevokedAt.IsZero() {
		return "revoked"
	}
	if !r.ExpiresAt.IsZero() && now.After(r.ExpiresAt) {
		return "expired"
	}
	return "active"
}

// HasScope reports whether the token authorizes the given scope.
func (r TokenRecord) HasScope(scope string) bool {
	for _, s := range r.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// TokenSummary is a safe, hash-free view suitable for CLI/JSON output.
type TokenSummary struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	DeviceID  string    `json:"device_id"`
	Scopes    []string  `json:"scopes"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	RevokedAt time.Time `json:"revoked_at,omitempty"`
}

// TokenStore manages hashed relay tokens in a 0600 JSON file (no raw secrets stored).
type TokenStore struct {
	mu   sync.RWMutex
	path string
}

// DefaultTokenStorePath returns ~/.config/xteink-cli/relay-tokens.json.
func DefaultTokenStorePath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "relay-tokens.json"), nil
}

// NewTokenStore creates a TokenStore backed by path.
func NewTokenStore(path string) *TokenStore {
	return &TokenStore{path: path}
}

// HashToken returns the lowercase hex SHA-256 digest of a raw relay token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}

// Create generates a new high-entropy scoped relay token, persists only its SHA-256 hash,
// and returns the raw token ONCE along with its record.
func (s *TokenStore) Create(name, deviceID string, scopes []string, ttl time.Duration, now time.Time) (string, TokenRecord, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", TokenRecord{}, errors.New("token name is required")
	}
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return "", TokenRecord{}, errors.New("device_id is required to scope relay token")
	}
	if ttl <= 0 {
		return "", TokenRecord{}, errors.New("token ttl must be positive")
	}
	if len(scopes) == 0 {
		scopes = []string{ScopeSend, ScopeTasksRead}
	}

	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", TokenRecord{}, fmt.Errorf("generate random token: %w", err)
	}
	rawToken := TokenPrefix + base64.RawURLEncoding.EncodeToString(rawBytes)

	idBytes := make([]byte, 6)
	if _, err := rand.Read(idBytes); err != nil {
		return "", TokenRecord{}, fmt.Errorf("generate token id: %w", err)
	}
	id := "tok_" + hex.EncodeToString(idBytes)

	rec := TokenRecord{
		ID:        id,
		Name:      name,
		SHA256:    HashToken(rawToken),
		DeviceID:  deviceID,
		Scopes:    scopes,
		CreatedAt: now.UTC(),
		ExpiresAt: now.UTC().Add(ttl),
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.loadUnlocked()
	if err != nil {
		return "", TokenRecord{}, err
	}
	recs = append(recs, rec)
	if err := s.saveUnlocked(recs); err != nil {
		return "", TokenRecord{}, err
	}
	return rawToken, rec, nil
}

// Verify checks a presented bearer token in constant time and enforces revocation & expiry.
func (s *TokenStore) Verify(rawToken string, now time.Time) (*TokenRecord, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, ErrTokenInvalid
	}
	presentedHash := []byte(HashToken(rawToken))

	s.mu.RLock()
	recs, err := s.loadUnlocked()
	s.mu.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("load relay token store: %w", err)
	}

	for i := range recs {
		storedHash := []byte(recs[i].SHA256)
		if len(storedHash) == len(presentedHash) && subtle.ConstantTimeCompare(storedHash, presentedHash) == 1 {
			rec := recs[i]
			if !rec.RevokedAt.IsZero() {
				return nil, ErrTokenRevoked
			}
			if !rec.ExpiresAt.IsZero() && now.UTC().After(rec.ExpiresAt) {
				return nil, ErrTokenExpired
			}
			return &rec, nil
		}
	}
	return nil, ErrTokenInvalid
}

// Revoke immediately revokes a token by ID or exact name.
func (s *TokenStore) Revoke(idOrName string, now time.Time) (*TokenSummary, error) {
	idOrName = strings.TrimSpace(idOrName)
	if idOrName == "" {
		return nil, errors.New("token id or name is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.loadUnlocked()
	if err != nil {
		return nil, err
	}
	for i := range recs {
		if recs[i].ID == idOrName || recs[i].Name == idOrName {
			if recs[i].RevokedAt.IsZero() {
				recs[i].RevokedAt = now.UTC()
			}
			if err := s.saveUnlocked(recs); err != nil {
				return nil, err
			}
			sum := summarizeRecord(recs[i], now.UTC())
			return &sum, nil
		}
	}
	return nil, fmt.Errorf("relay token %q not found", idOrName)
}

// List returns hash-free summaries of all relay tokens.
func (s *TokenStore) List(now time.Time) ([]TokenSummary, error) {
	s.mu.RLock()
	recs, err := s.loadUnlocked()
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	out := make([]TokenSummary, 0, len(recs))
	for _, r := range recs {
		out = append(out, summarizeRecord(r, now.UTC()))
	}
	return out, nil
}

func summarizeRecord(r TokenRecord, now time.Time) TokenSummary {
	return TokenSummary{
		ID:        r.ID,
		Name:      r.Name,
		DeviceID:  r.DeviceID,
		Scopes:    r.Scopes,
		Status:    r.Status(now),
		CreatedAt: r.CreatedAt,
		ExpiresAt: r.ExpiresAt,
		RevokedAt: r.RevokedAt,
	}
}

func (s *TokenStore) loadUnlocked() ([]TokenRecord, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []TokenRecord{}, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return []TokenRecord{}, nil
	}
	var recs []TokenRecord
	if err := json.Unmarshal(data, &recs); err != nil {
		return nil, fmt.Errorf("parse relay token store: %w", err)
	}
	return recs, nil
}

func (s *TokenStore) saveUnlocked(recs []TokenRecord) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
