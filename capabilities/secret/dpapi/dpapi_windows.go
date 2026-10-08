// Package dpapi stores secrets encrypted with Windows DPAPI: only the same
// Windows user on the same machine can decrypt them.
package dpapi

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"tealprint/internal/secret"
)

// Store keeps one encrypted file per secret in dir.
type Store struct{ dir string }

// New returns a store in dir (created on first write).
func New(dir string) *Store { return &Store{dir: dir} }

func (s *Store) path(name string) string { return filepath.Join(s.dir, name+".bin") }

// Set implements secret.Store.
func (s *Store) Set(name string, value []byte) error {
	if err := secret.CheckName(name); err != nil {
		return err
	}
	enc, err := protect(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp := s.path(name) + ".tmp"
	if err := os.WriteFile(tmp, enc, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(name))
}

// Get implements secret.Store.
func (s *Store) Get(name string) ([]byte, error) {
	if err := secret.CheckName(name); err != nil {
		return nil, err
	}
	enc, err := os.ReadFile(s.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, secret.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return unprotect(enc)
}

// Delete implements secret.Store.
func (s *Store) Delete(name string) error {
	if err := secret.CheckName(name); err != nil {
		return err
	}
	err := os.Remove(s.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Has implements secret.Store.
func (s *Store) Has(name string) bool {
	if secret.CheckName(name) != nil {
		return false
	}
	_, err := os.Stat(s.path(name))
	return err == nil
}

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func protect(plain []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(plain), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func unprotect(enc []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(enc), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
