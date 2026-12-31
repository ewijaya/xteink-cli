package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type memKeyring struct {
	data map[string]string
	err  error
}

func (m *memKeyring) Get(service, user string) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	v, ok := m.data[service+"/"+user]
	if !ok {
		return "", errors.New("secret not found")
	}
	return v, nil
}

func (m *memKeyring) Set(service, user, secret string) error {
	if m.err != nil {
		return m.err
	}
	if m.data == nil {
		m.data = map[string]string{}
	}
	m.data[service+"/"+user] = secret
	return nil
}

func (m *memKeyring) Delete(service, user string) error {
	if m.err != nil {
		return m.err
	}
	delete(m.data, service+"/"+user)
	return nil
}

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

func TestStoreKeyringSuccessAndClear(t *testing.T) {
	t.Setenv("XTEINK_TOKEN", "")
	t.Setenv("XT_TOKEN", "")
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	t.Setenv("XTEINK_SECRET_DIR", "")

	kr := &memKeyring{}
	store := &Store{Keyring: kr}
	backend, err := store.Save(&Credentials{
		AccessToken: "tok_keyring_1",
		Region:      "cc",
	})
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if backend != "keyring" {
		t.Fatalf("expected keyring backend, got %q", backend)
	}

	loaded, err := store.Load()
	if err != nil || loaded == nil || loaded.AccessToken != "tok_keyring_1" || loaded.Backend != "keyring" {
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

func TestStoreManagedSecretDirectory(t *testing.T) {
	managedDir := t.TempDir()
	t.Setenv("XTEINK_TOKEN", "")
	t.Setenv("XT_TOKEN", "")
	t.Setenv("CREDENTIALS_DIRECTORY", managedDir)
	t.Setenv("XTEINK_SECRET_DIR", "")

	store := &Store{DisableKeyring: true}
	backend, err := store.Save(&Credentials{
		AccessToken: "tok_managed_1",
		Region:      "cc",
	})
	if err != nil {
		t.Fatalf("Save to managed secret dir failed: %v", err)
	}
	if backend != "managed-secret" {
		t.Fatalf("expected managed-secret backend, got %q", backend)
	}
	info, err := os.Stat(filepath.Join(managedDir, managedCredFilename))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 on managed secret, got %o", perm)
	}
	loaded, err := store.Load()
	if err != nil || loaded == nil || loaded.AccessToken != "tok_managed_1" || loaded.Backend != "managed-secret" {
		t.Fatalf("Load from managed secret dir mismatch: creds=%+v err=%v", loaded, err)
	}
}

func TestStoreMissingSecureStorageFailsClosedNoPlaintext(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("XTEINK_CONFIG_DIR", cfgDir)
	t.Setenv("XTEINK_TOKEN", "")
	t.Setenv("XT_TOKEN", "")
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	t.Setenv("XTEINK_SECRET_DIR", "")

	// Simulate an unavailable OS keyring and no managed secret store.
	store := &Store{
		Keyring: &memKeyring{err: errors.New("dbus secret service unavailable")},
	}
	_, err := store.Save(&Credentials{AccessToken: "must_not_be_written_plaintext"})
	if !errors.Is(err, ErrSecureStorageUnavailable) {
		t.Fatalf("expected ErrSecureStorageUnavailable, got %v", err)
	}

	// Verify NO plaintext credentials file was created in XTEINK_CONFIG_DIR.
	entries, rErr := os.ReadDir(cfgDir)
	if rErr != nil {
		t.Fatal(rErr)
	}
	if len(entries) != 0 {
		t.Fatalf("expected zero plaintext files written to config dir, found %d", len(entries))
	}

	// Also verify SaveRelay fails closed when secure storage is unavailable.
	_, rSaveErr := store.SaveRelay(&RelayCredentials{RelayToken: "xtr_secret"})
	if !errors.Is(rSaveErr, ErrSecureStorageUnavailable) {
		t.Fatalf("expected ErrSecureStorageUnavailable on SaveRelay, got %v", rSaveErr)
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
