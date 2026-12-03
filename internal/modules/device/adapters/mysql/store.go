// Package mysql persists physical device instances.
package mysql

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
	inframysql "github.com/NSObjects/PersonaOS/internal/platform/infrastructure/mysql"
)

const deviceIDPredicate = "id = ?"

// Store implements the device persistence boundary.
type Store struct{ db *gorm.DB }

type instanceModel struct {
	ID           int64   `gorm:"primaryKey"`
	MAC          *string `gorm:"type:char(17);uniqueIndex"`
	DeviceTypeID int64   `gorm:"not null;index"`
	Enabled      bool    `gorm:"not null"`
	TokenHash    []byte  `gorm:"type:binary(32);not null"`
	CreatedAt    time.Time
}

func (instanceModel) TableName() string { return "device_instances" }

// NewStore initializes the device instance table.
func NewStore(ctx context.Context, db *gorm.DB) (*Store, error) {
	if err := db.WithContext(ctx).AutoMigrate(&instanceModel{}); err != nil {
		return nil, apperr.WrapDatabase(err, "migrate device instances")
	}
	return &Store{db: db}, nil
}

func (m instanceModel) domain() domain.Instance {
	d := domain.Instance{ID: m.ID, DeviceTypeID: m.DeviceTypeID, Enabled: m.Enabled, CreatedAt: m.CreatedAt}
	if m.MAC != nil {
		d.MAC = *m.MAC
	}
	copy(d.TokenHash[:], m.TokenHash)
	return d
}

// Create stores only the digest, never the plaintext credential.
func (s *Store) Create(ctx context.Context, d domain.Instance) (domain.Instance, error) {
	row := instanceModel{MAC: &d.MAC, DeviceTypeID: d.DeviceTypeID, Enabled: d.Enabled, TokenHash: d.TokenHash[:]}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return domain.Instance{}, inframysql.MapWriteError(err, "device MAC already registered", "create device instance")
	}
	return row.domain(), nil
}

// FindByMAC loads the authentication record for the firmware Device-Id.
func (s *Store) FindByMAC(ctx context.Context, mac string) (domain.Instance, error) {
	return s.find(ctx, "mac = ?", mac)
}

func (s *Store) find(ctx context.Context, predicate string, value any) (domain.Instance, error) {
	var row instanceModel
	err := s.db.WithContext(ctx).First(&row, predicate, value).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.Instance{}, domain.ErrUnauthorized
	}
	if err != nil {
		return domain.Instance{}, apperr.WrapDatabase(err, "find device instance")
	}
	if len(row.TokenHash) != sha256.Size {
		return domain.Instance{}, domain.ErrUnauthorized
	}
	return row.domain(), nil
}

// List loads only non-secret columns.
func (s *Store) List(ctx context.Context) ([]domain.Instance, error) {
	var rows []instanceModel
	if err := s.db.WithContext(ctx).Omit("TokenHash").Order("id").Find(&rows).Error; err != nil {
		return nil, apperr.WrapDatabase(err, "list device instances")
	}
	out := make([]domain.Instance, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.domain())
	}
	return out, nil
}

// Revoke atomically disables the stored instance.
func (s *Store) Revoke(ctx context.Context, id int64) error {
	result := s.db.WithContext(ctx).Model(&instanceModel{}).Where(deviceIDPredicate, id).Update("enabled", false)
	if result.Error != nil {
		return apperr.WrapDatabase(result.Error, "revoke device instance")
	}
	if result.RowsAffected == 0 {
		_, err := s.find(ctx, deviceIDPredicate, id)
		if errors.Is(err, domain.ErrUnauthorized) {
			return apperr.NewNotFound("device instance")
		}
		return err
	}
	return nil
}

// Reissue atomically replaces a revoked instance's binding and token digest.
// A concurrent reissue cannot issue a second valid credential.
func (s *Store) Reissue(ctx context.Context, id, typeID int64, hash [sha256.Size]byte) (domain.Instance, error) {
	var device domain.Instance
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&instanceModel{}).Where(deviceIDPredicate+" AND enabled = ? AND mac IS NOT NULL", id, false).
			Updates(map[string]any{"device_type_id": typeID, "enabled": true, "token_hash": hash[:]})
		if result.Error != nil {
			return apperr.WrapDatabase(result.Error, "reissue device credential")
		}
		if result.RowsAffected != 1 {
			return apperr.NewConflict("device must be registered and revoked before reissue")
		}
		var err error
		device, err = (&Store{db: tx}).find(ctx, deviceIDPredicate, id)
		return err
	})
	return device, err
}
