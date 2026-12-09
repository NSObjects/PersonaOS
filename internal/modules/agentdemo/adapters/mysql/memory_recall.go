package mysql

import (
	"context"
	"strings"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

var _ memory.EntrySearcher = (*Store)(nil)

// SearchEntries matches literal keywords against normalized entry content.
// Scope is supplied by the authenticated runtime, not by the model. LOCATE
// treats SQL wildcard characters literally; all values use bound parameters.
func (s *Store) SearchEntries(ctx context.Context, scope memory.Scope, keywords []string, limit int) ([]memory.Entry, error) {
	if ctx == nil || scope.OwnerID <= 0 || scope.CharacterID <= 0 {
		return nil, apperr.NewBadRequest("invalid memory search scope")
	}
	if err := memory.ValidateRecallKeywords(keywords, limit); err != nil {
		return nil, apperr.NewBadRequest(err.Error())
	}
	conditions := make([]string, 0, len(keywords))
	args := make([]any, 0, len(keywords))
	for _, keyword := range keywords {
		conditions = append(conditions, "LOCATE(?, content) > 0")
		args = append(args, keyword)
	}
	var rows []memoryEntryModel
	if err := s.db.WithContext(ctx).Where(scopePredicate, scope.OwnerID, scope.CharacterID).
		Where("("+strings.Join(conditions, " OR ")+")", args...).
		Order("updated_at DESC, id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, apperr.WrapDatabase(err, "search published memory entries")
	}
	return memoryEntries(scope, rows), nil
}
