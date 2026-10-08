// Package secret defines where API keys live. Keys are never written to the
// event log and never returned to clients (spec 11).
package secret

import (
	"errors"
	"fmt"
	"regexp"
)

// ErrNotFound means no secret is stored under the name.
var ErrNotFound = errors.New("secret: not found")

// Store keeps secrets. Implementations are capabilities (for example Windows DPAPI).
type Store interface {
	Set(name string, value []byte) error
	Get(name string) ([]byte, error)
	Delete(name string) error
	Has(name string) bool
}

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// CheckName rejects names that could escape a storage folder.
func CheckName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("secret: invalid name %q", name)
	}
	return nil
}
