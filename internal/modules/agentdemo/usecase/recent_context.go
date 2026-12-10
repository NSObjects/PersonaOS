package usecase

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"
)

const (
	recentHistoryHighWater = 5000
	recentHistoryLowWater  = 4000
	historyExcerptNotice   = "…（历史回复已截断）"
	// These are transport safety limits, not conversation window sizes.
	maxHistoryInputBytes = 128 * 1024
	maxHistoryInputItems = recentHistoryHighWater
)

// trimRecentHistory retains the newest contiguous conversation suffix. Session
// history contains a user message followed by one or more delivered assistant
// messages; never retain only the assistant part of a removed exchange. A caller's incomplete legacy history is
// accepted but also bounded. No tokenizer or external call is required.
func trimRecentHistory(history []Message) []Message {
	total := 0
	for _, item := range history {
		total += utf8.RuneCountInString(item.Content)
	}
	if total <= recentHistoryHighWater {
		return history
	}
	start := 0
	for start < len(history) && (total > recentHistoryLowWater || history[start].Role != string(schema.User)) {
		total -= utf8.RuneCountInString(history[start].Content)
		start++
	}
	return slices.Clone(history[start:])
}

// recentReplyExcerpt prevents a single unusually long response from evicting
// even its own question. The full reply is still delivered and archived by the
// existing memory path. Only the rolling context receives a marked excerpt.
func recentReplyExcerpt(user, reply string) string {
	available := recentHistoryLowWater - utf8.RuneCountInString(user)
	if utf8.RuneCountInString(reply) <= available {
		return reply
	}
	keep := max(0, available-utf8.RuneCountInString(historyExcerptNotice))
	count := 0
	for offset := range reply {
		if count == keep {
			return strings.Clone(reply[:offset]) + historyExcerptNotice
		}
		count++
	}
	return reply
}

// AppendRecentExchange adds one completed exchange using the shared rolling
// context budget. The supplied history is owned by the caller's session.
func AppendRecentExchange(history []Message, user, reply string) []Message {
	user = strings.TrimSpace(user)
	if user == "" || strings.TrimSpace(reply) == "" {
		return history
	}
	history = append(history, Message{Role: string(schema.User), Content: user}, Message{Role: string(schema.Assistant), Content: recentReplyExcerpt(user, reply)})
	return trimRecentHistory(history)
}

// appendIdleFollowUp records a delivered assistant utterance without inventing
// a user turn. The existing character budget trims complete exchange groups.
func appendIdleFollowUp(history []Message, reply string) []Message {
	if strings.TrimSpace(reply) == "" {
		return history
	}
	return trimRecentHistory(append(history, Message{Role: string(schema.Assistant), Content: reply}))
}
