package mysql

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

type knowledgeSourceModel struct {
	Version   string `gorm:"type:varchar(64);primaryKey"`
	Filename  string `gorm:"type:varchar(255);not null"`
	Content   string `gorm:"type:mediumtext;not null"`
	CreatedAt time.Time
}

func (knowledgeSourceModel) TableName() string { return "knowledge_sources" }

// SaveKnowledgeSource preserves original documents for immutable index versions.
func (s *ResourceStore) SaveKnowledgeSource(ctx context.Context, version, filename, text string) error {
	row := knowledgeSourceModel{Version: version, Filename: filename, Content: text}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return apperr.WrapDatabase(err, "archive knowledge document")
	}
	return nil
}

// LoadKnowledgeSource reads an archived original by its immutable revision.
func (s *ResourceStore) LoadKnowledgeSource(ctx context.Context, version string) (string, string, error) {
	var row knowledgeSourceModel
	if err := s.db.WithContext(ctx).First(&row, "version = ?", version).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", "", apperr.NewNotFound("knowledge source")
		}
		return "", "", apperr.WrapDatabase(err, "read knowledge source")
	}
	return row.Filename, row.Content, nil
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
