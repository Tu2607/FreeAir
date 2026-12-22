//go:build !darwin && !windows

package credstore

import (
	"errors"

	"freeair/internal/transport"
)

// newIdentityStore fails because there is no protected key storage here.
func newIdentityStore(string, Role) (transport.IdentityStore, error) {
	return nil, errors.New("credstore: no protected key storage on this platform")
}
