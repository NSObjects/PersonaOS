// Package usecase coordinates device provisioning and authentication.
package usecase

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// Store persists device credentials and server-owned bindings.
type Store interface {
	Create(context.Context, domain.Instance) (domain.Instance, error)
	Find(context.Context, int64) (domain.Instance, error)
	List(context.Context) ([]domain.Instance, error)
	Revoke(context.Context, int64) error
}

// TypeValidator verifies that the target type is available for provisioning.
type TypeValidator func(context.Context, int64) error

// Usecase owns the credential lifecycle, separate from administrator tokens.
type Usecase struct {
	store    Store
	validate TypeValidator
}

// New constructs a device usecase.
func New(store Store, validate TypeValidator) *Usecase {
	return &Usecase{store: store, validate: validate}
}

// Provisioned contains the only plaintext credential returned by provisioning.
type Provisioned struct {
	Device domain.Instance `json:"device"`
	Token  string          `json:"token"`
}

// Provision creates a new device bound to a validated device type.
func (u *Usecase) Provision(ctx context.Context, deviceTypeID int64) (Provisioned, error) {
	if deviceTypeID <= 0 {
		return Provisioned{}, apperr.NewBadRequest("invalid device type id")
	}
	if err := u.validate(ctx, deviceTypeID); err != nil {
		return Provisioned{}, err
	}
	token, hash, err := domain.NewCredential()
	if err != nil {
		return Provisioned{}, err
	}
	device, err := u.store.Create(ctx, domain.Instance{DeviceTypeID: deviceTypeID, Enabled: true, TokenHash: hash})
	if err != nil {
		return Provisioned{}, err
	}
	device.TokenHash = [sha256.Size]byte{}
	return Provisioned{Device: device, Token: token}, nil
}

// Authenticate resolves the current binding using device-specific credentials.
func (u *Usecase) Authenticate(ctx context.Context, id int64, token string) (domain.Instance, error) {
	if id <= 0 || token == "" {
		return domain.Instance{}, apperr.NewUnauthorized()
	}
	device, err := u.store.Find(ctx, id)
	if errors.Is(err, domain.ErrUnauthorized) {
		return domain.Instance{}, apperr.NewUnauthorized()
	}
	if err != nil {
		return domain.Instance{}, err
	}
	if _, err := device.Authenticate(token); err != nil {
		return domain.Instance{}, apperr.NewUnauthorized()
	}
	device.TokenHash = [sha256.Size]byte{}
	return device, nil
}

// List returns device metadata without credential material.
func (u *Usecase) List(ctx context.Context) ([]domain.Instance, error) {
	devices, err := u.store.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range devices {
		devices[i].TokenHash = [sha256.Size]byte{}
	}
	return devices, nil
}

// Revoke disables the instance and invalidates its credential.
func (u *Usecase) Revoke(ctx context.Context, id int64) error {
	if id <= 0 {
		return apperr.NewBadRequest("invalid device id")
	}
	return u.store.Revoke(ctx, id)
}
