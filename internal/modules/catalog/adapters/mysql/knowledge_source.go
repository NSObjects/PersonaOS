package mysql

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

type knowledgeSourceModel struct {
	Version          string  `gorm:"type:varchar(64);primaryKey"`
	Filename         string  `gorm:"type:varchar(255);not null"`
	Content          string  `gorm:"type:mediumtext;not null"`
	RawContent       []byte  `gorm:"type:mediumblob"`
	ProcessingConfig *string `gorm:"type:text"`
	CreatedAt        time.Time
}

func (knowledgeSourceModel) TableName() string { return "knowledge_sources" }

// SaveKnowledgeSource preserves original documents for immutable index versions.
func (s *ResourceStore) SaveKnowledgeSource(ctx context.Context, version, filename, text string) error {
	return s.saveKnowledgeSource(ctx, knowledgeSourceModel{Version: version, Filename: filename, Content: text})
}

// SaveKnowledgeSourceWithProcessing archives input and its immutable processing settings together.
func (s *ResourceStore) SaveKnowledgeSourceWithProcessing(ctx context.Context, version, filename, text string, profile knowledgeprocessing.Profile) error {
	if err := profile.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	config := string(data)
	return s.saveKnowledgeSource(ctx, knowledgeSourceModel{Version: version, Filename: filename, Content: text, ProcessingConfig: &config})
}

func (s *ResourceStore) saveKnowledgeSource(ctx context.Context, row knowledgeSourceModel) error {
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return apperr.WrapDatabase(err, "archive knowledge document")
	}
	return nil
}

// LoadKnowledgeSource reads an archived original by its immutable revision.
func (s *ResourceStore) LoadKnowledgeSource(ctx context.Context, version string) (string, string, error) {
	row, err := s.loadKnowledgeSource(ctx, version)
	if err != nil {
		return "", "", err
	}
	if row.RawContent != nil {
		return "", "", apperr.NewBadRequest("knowledge source requires binary reader")
	}
	return row.Filename, row.Content, nil
}

// LoadKnowledgeSourceWithProcessing reads archived settings; nil indicates a legacy row.
func (s *ResourceStore) LoadKnowledgeSourceWithProcessing(ctx context.Context, version string) (string, string, *knowledgeprocessing.Profile, error) {
	row, err := s.loadKnowledgeSource(ctx, version)
	if err != nil {
		return "", "", nil, err
	}
	if row.RawContent != nil {
		return "", "", nil, apperr.NewBadRequest("knowledge source requires binary reader")
	}
	profile, err := decodeKnowledgeProfile(row.ProcessingConfig)
	return row.Filename, row.Content, profile, err
}

func decodeKnowledgeProfile(config *string) (*knowledgeprocessing.Profile, error) {
	if config == nil {
		return nil, nil
	}
	var profile knowledgeprocessing.Profile
	if err := json.Unmarshal([]byte(*config), &profile); err != nil {
		return nil, err
	}
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	return &profile, nil
}

func (s *ResourceStore) loadKnowledgeSource(ctx context.Context, version string) (knowledgeSourceModel, error) {
	var row knowledgeSourceModel
	if err := s.db.WithContext(ctx).First(&row, "version = ?", version).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return knowledgeSourceModel{}, apperr.NewNotFound("knowledge source")
		}
		return knowledgeSourceModel{}, apperr.WrapDatabase(err, "read knowledge source")
	}
	return row, nil
}

// UpdateKnowledgeReference changes only the version pointer, preserving all
// other resource metadata. The expected reference prevents lost updates.
func (s *ResourceStore) UpdateKnowledgeReference(ctx context.Context, id int64, expected, next string) error {
	if id <= 0 || expected == "" || next == "" || expected == next || len(next) > 512 {
		return apperr.NewBadRequest("invalid knowledge version update")
	}
	result := s.db.WithContext(ctx).Model(&resourceModel{}).
		Where("id = ? AND kind = ? AND BINARY reference = ?", id, string(domain.ResourceKnowledgeBase), expected).
		Updates(map[string]any{"reference": next, updatedAtColumn: time.Now().UTC()})
	if result.Error != nil {
		return apperr.WrapDatabase(result.Error, "update knowledge reference")
	}
	if result.RowsAffected == 0 {
		return apperr.NewConflict("knowledge version changed")
	}
	return nil
}
