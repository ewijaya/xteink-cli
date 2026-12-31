package auth

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func makeTestJWT(t *testing.T, exp int64) string {
	t.Helper()
	h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	pBytes, _ := json.Marshal(map[string]any{"sub": "u1", "exp": exp, "iat": exp - 3600})
	p := base64.RawURLEncoding.EncodeToString(pBytes)
	return h + "." + p + ".sig"
}

func TestDecodeJWTClaims(t *testing.T) {
	future := time.Now().Add(2 * time.Hour).Unix()
	claims, err := DecodeJWTClaims(makeTestJWT(t, future))
	if err != nil {
		t.Fatalf("DecodeJWTClaims failed: %v", err)
	}
	if claims.Subject != "u1" || claims.IsExpired(0) {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	past := time.Now().Add(-10 * time.Minute).Unix()
	expired, err := DecodeJWTClaims(makeTestJWT(t, past))
	if err != nil {
		t.Fatalf("DecodeJWTClaims expired failed: %v", err)
	}
	if !expired.IsExpired(0) {
		t.Fatalf("expected token to be expired: %+v", expired)
	}
}

func TestStoreFileFallbackAndPermissions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XTEINK_CONFIG_DIR", dir)
	t.Setenv("XTEINK_TOKEN", "")
	t.Setenv("XT_TOKEN", "")

	store := &Store{DisableKeyring: true}
	backend, err := store.Save(&Credentials{
		AccessToken: "tok_file_1",
		Region:      "cc",
	})
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if backend != "file" {
		t.Fatalf("expected file backend, got %q", backend)
	}

	info, err := os.Stat(filepath.Join(dir, "credentials.json"))
	if err != nil {
		t.Fatalf("stat credentials.json: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 permissions on credentials.json, got %o", perm)
	}

	loaded, err := store.Load()
	if err != nil || loaded == nil || loaded.AccessToken != "tok_file_1" || loaded.Backend != "file" {
		t.Fatalf("Load mismatch: creds=%+v err=%v", loaded, err)
	}

	if err := store.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	after, err := store.Load()
	if err != nil || after != nil {
		t.Fatalf("expected nil credentials after Clear, got %+v err=%v", after, err)
	}
}

func TestStoreEnvPrecedence(t *testing.T) {
	t.Setenv("XTEINK_TOKEN", "env_override_token")
	store := &Store{DisableKeyring: true}
	creds, err := store.Load()
	if err != nil || creds == nil || creds.AccessToken != "env_override_token" || creds.Backend != "env" {
		t.Fatalf("expected env token, got %+v err=%v", creds, err)
	}
}
