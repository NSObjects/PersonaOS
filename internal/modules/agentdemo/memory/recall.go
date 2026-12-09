package memory

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	// MaxRecallKeywords bounds the number of literal search terms.
	MaxRecallKeywords = 4
	// MaxRecallKeywordRunes bounds each literal keyword.
	MaxRecallKeywordRunes = 32
	// MaxRecallEntries bounds the number of records in one recall result.
	MaxRecallEntries = 5
)

// EntrySearcher searches only published entries in one server-owned scope.
type EntrySearcher interface {
	SearchEntries(context.Context, Scope, []string, int) ([]Entry, error)
}

// ValidateRecallKeywords checks the shared adapter and tool search contract.
func ValidateRecallKeywords(keywords []string, limit int) error {
	if len(keywords) < 1 || len(keywords) > MaxRecallKeywords || limit < 1 || limit > MaxRecallEntries {
		return errors.New("invalid memory search bounds")
	}
	for _, keyword := range keywords {
		if !utf8.ValidString(keyword) || strings.TrimSpace(keyword) == "" || utf8.RuneCountInString(keyword) > MaxRecallKeywordRunes {
			return errors.New("invalid memory search keyword")
		}
	}
	return nil
}
