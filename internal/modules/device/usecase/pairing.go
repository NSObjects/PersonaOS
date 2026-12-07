package usecase

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// Pairing enrolls a board into the deployment's default device type.
type Pairing struct {
	store         Store
	checkActive   TypeValidator
	defaultTypeID int64
	credentialKey []byte
}

// NewPairing constructs the enrollment policy from validated deployment settings.
func NewPairing(store Store, checkActive TypeValidator, defaultTypeID int64, credentialKey string) *Pairing {
	return &Pairing{
		store: store, checkActive: checkActive, defaultTypeID: defaultTypeID,
		credentialKey: []byte(credentialKey),
	}
}

// Enroll accepts authorized firmware with a MAC and persisted client UUID. Retried responses
// have the same token without storing plaintext or replacing existing bindings.
func (p *Pairing) Enroll(ctx context.Context, mac, clientID string) (string, error) {
	mac, err := domain.NormalizeMAC(mac)
	if err != nil {
		return "", apperr.NewBadRequest("invalid device MAC address")
	}
	client, err := uuid.Parse(clientID)
	if err != nil || client.Version() != 4 || client.Variant() != uuid.RFC4122 {
		return "", apperr.NewBadRequest("invalid device client UUID")
	}

	// The server-only key keeps the pairing code from being sufficient to
	// compute a device credential. Including the UUID fences a retry to the
	// original firmware identity even if another board presents the same MAC.
	keyed := hmac.New(sha256.New, p.credentialKey)
	if _, err := fmt.Fprintf(keyed, "personaos-ota-v1:%s:%s", mac, client.String()); err != nil {
		return "", fmt.Errorf("derive device credential: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(keyed.Sum(nil))
	if err := p.ensureDevice(ctx, mac, token); err != nil {
		return "", err
	}
	return token, nil
}

func (p *Pairing) ensureDevice(ctx context.Context, mac, token string) error {
	device, err := p.store.FindByMAC(ctx, mac)
	if err == nil {
		return p.checkExisting(ctx, device, token)
	}
	if !errors.Is(err, domain.ErrUnauthorized) {
		return fmt.Errorf("find device for OTA pairing: %w", err)
	}
	if err := p.checkActive(ctx, p.defaultTypeID); err != nil {
		return fmt.Errorf("load default OTA device type: %w", err)
	}
	_, err = p.store.Create(ctx, domain.Instance{
		MAC: mac, DeviceTypeID: p.defaultTypeID, Enabled: true, TokenHash: sha256.Sum256([]byte(token)),
	})
	if err == nil {
		return nil
	}
	if app, ok := apperr.Parse(err); !ok || app.Code() != apperr.ErrConflict {
		return fmt.Errorf("create device from OTA pairing: %w", err)
	}
	// The unique MAC index arbitrates concurrent first requests across
	// processes. Authenticate the winning row before returning a token.
	device, err = p.store.FindByMAC(ctx, mac)
	if err != nil {
		return fmt.Errorf("read device after concurrent OTA pairing: %w", err)
	}
	return p.checkExisting(ctx, device, token)
}

func (p *Pairing) checkExisting(ctx context.Context, device domain.Instance, token string) error {
	typeID, err := device.Authenticate(token)
	if err != nil {
		return apperr.NewUnauthorized()
	}
	return p.checkActive(ctx, typeID)
}
