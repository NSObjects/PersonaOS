// Package domain defines physical device identity independently of administrators.
package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"time"
)

const credentialBytes = 32

// ErrUnauthorized is deliberately identical for unknown, revoked and invalid credentials.
var ErrUnauthorized = errors.New("invalid device credential")

// Instance is a physical device bound to a server-selected product type.
type Instance struct {
	ID           int64             `json:"id"`
	MAC          string            `json:"mac"`
	DeviceTypeID int64             `json:"device_type_id"`
	Enabled      bool              `json:"enabled"`
	TokenHash    [sha256.Size]byte `json:"-"`
	CreatedAt    time.Time         `json:"created_at"`
}

// NormalizeMAC accepts only six-octet unicast hardware addresses.
func NormalizeMAC(value string) (string, error) {
	mac, err := net.ParseMAC(strings.TrimSpace(value))
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
		return "", errors.New("invalid device MAC address")
	}
	return mac.String(), nil
}

// NewCredential returns a one-time plaintext credential and its storage digest.
func NewCredential() (string, [sha256.Size]byte, error) {
	var secret [credentialBytes]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", [sha256.Size]byte{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	return token, sha256.Sum256([]byte(token)), nil
}

// Authenticate returns only the bound product type, never an admin identity.
func (d Instance) Authenticate(token string) (int64, error) {
	if d.ID <= 0 || d.DeviceTypeID <= 0 || !d.Enabled || len(token) != base64.RawURLEncoding.EncodedLen(credentialBytes) {
		return 0, ErrUnauthorized
	}
	digest := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(digest[:], d.TokenHash[:]) != 1 {
		return 0, ErrUnauthorized
	}
	return d.DeviceTypeID, nil
}
