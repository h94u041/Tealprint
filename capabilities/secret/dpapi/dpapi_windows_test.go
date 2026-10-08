package dpapi_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"tealprint/capabilities/secret/dpapi"
	"tealprint/internal/secret"
)

func TestRoundTripIsEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	s := dpapi.New(dir)
	key := []byte("sk-ant-test-1234567890")
	if err := s.Set("anthropic", key); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "anthropic.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, key) {
		t.Fatal("secret is stored in plain text")
	}
	got, err := s.Get("anthropic")
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("Get = (%q, %v)", got, err)
	}
	if !s.Has("anthropic") {
		t.Fatal("Has = false after Set")
	}
	if err := s.Delete("anthropic"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("anthropic"); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
	}
	if err := s.Set("../escape", key); err == nil {
		t.Fatal("path-escaping name accepted")
	}
}
