package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

const consolidationCandidateLimit = 8

const entryConsolidationInstruction = "\n此外可在同一个 update 对象中返回 entries 数组（最多8条），每条包含 kind、content、source_index、quote、target_index。" +
	"kind 只允许 preference、experience、agreement、goal；content 最多300字符，仅记录明确陈述且长期有价值的信息。" +
	"source_index 是 dialogs 的编号；quote 必须是该条 user 原文的连续精确子串（最多200字符），不要引用助手、截断标记或任何敏感信息。" +
	"target_index=0 创建，已有记忆的明确修正使用 existing_entries 中对应编号；不要编造编号，不要重复保存相同内容，不因未提及就删除旧记忆。" +
	"明确修正时，content 只写更正后当前有效的事实。旧值、曾用名和被否定的信息只保留在 quote 证据中，不写进更新后的 stable/dynamic 或 content。" +
	"例如用户说‘我的工作室现在叫松庭，旧称林屋停用’，content 写‘用户的工作室名为松庭’，quote 引用用户原话，target_index 指向旧条目。" +
	"不需要改变摘要但有新条目时仍返回 update，stable/dynamic 保持原值；没有任何变化时返回 noop 且不附 entries。"

type entryConsolidationStore interface {
	memory.EntryPublisher
	memory.EntryCandidateReader
}

type consolidationCandidate struct {
	Index   int              `json:"index"`
	Kind    memory.EntryKind `json:"kind"`
	Content string           `json:"content"`
}

type modelMemoryEntry struct {
	Kind        memory.EntryKind `json:"kind"`
	Content     string           `json:"content"`
	SourceIndex int              `json:"source_index"`
	Quote       string           `json:"quote"`
	TargetIndex int              `json:"target_index"`
}

func withEntryCandidates(input consolidationInput, candidates []memory.Entry) consolidationInput {
	for i := range input.Dialogs {
		input.Dialogs[i].SourceIndex = i + 1
	}
	input.ExistingEntries = make([]consolidationCandidate, 0, len(candidates))
	for i, entry := range candidates {
		input.ExistingEntries = append(input.ExistingEntries, consolidationCandidate{
			Index: i + 1, Kind: entry.Kind, Content: entry.Content,
		})
	}
	return input
}

func (c *MemoryConsolidator) publishResult(ctx context.Context, scope memory.Scope, core memory.CoreState, next memory.CoreMemory, raw string, input consolidationInput, ids []int64, candidates []memory.Entry) error {
	if c.entries != nil {
		items, err := parseEntryMutations(raw, input, ids, candidates)
		if err != nil {
			return err
		}
		if len(items) > 0 {
			if err := c.entries.PublishMemoryEntries(ctx, scope, core.Version+1, next, items); err != nil {
				return fmt.Errorf("publish memory entries: %w", err)
			}
			return nil
		}
	}
	if next != core.CoreMemory {
		if err := c.store.PublishCore(ctx, scope, core.Version+1, next); err != nil {
			return fmt.Errorf("publish memory consolidation: %w", err)
		}
	}
	return nil
}

func parseEntryMutations(raw string, input consolidationInput, ids []int64, candidates []memory.Entry) ([]memory.EntryMutation, error) {
	var result struct {
		Action  string             `json:"action"`
		Entries []modelMemoryEntry `json:"entries"`
	}
	if err := json.Unmarshal([]byte(unwrapMemoryJSON(raw)), &result); err != nil {
		return nil, fmt.Errorf("decode memory entries: %w", err)
	}
	if len(result.Entries) == 0 {
		return nil, nil
	}
	if result.Action != consolidationUpdate || len(result.Entries) > memory.MaxEntryMutations {
		return nil, errors.New("invalid memory entry result")
	}
	items := make([]memory.EntryMutation, 0, len(result.Entries))
	for _, entry := range result.Entries {
		item, err := resolveMemoryEntry(entry, input, ids, candidates)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := memory.ValidateEntryMutations(items); err != nil {
		return nil, err
	}
	return suppressDuplicateEntries(items, candidates), nil
}

func resolveMemoryEntry(entry modelMemoryEntry, input consolidationInput, ids []int64, candidates []memory.Entry) (memory.EntryMutation, error) {
	source := entry.SourceIndex - 1
	if source < 0 || source >= len(ids) || source >= len(input.Dialogs) || entry.TargetIndex < 0 || entry.TargetIndex > len(candidates) {
		return memory.EntryMutation{}, errors.New("invalid memory entry index")
	}
	if !validCoreMemoryText(entry.Content) || !validCoreMemoryText(entry.Quote) ||
		strings.TrimSpace(entry.Quote) == "" || !strings.Contains(input.Dialogs[source].User, entry.Quote) {
		return memory.EntryMutation{}, errors.New("invalid memory entry content or evidence")
	}
	item := memory.EntryMutation{
		Kind: entry.Kind, Content: strings.TrimSpace(entry.Content),
		Evidence: memory.EntryEvidence{MessageID: ids[source], Quote: entry.Quote},
	}
	if entry.TargetIndex > 0 {
		target := candidates[entry.TargetIndex-1]
		item.ID, item.Revision = target.ID, target.Revision
	}
	return item, nil
}

func suppressDuplicateEntries(items []memory.EntryMutation, candidates []memory.Entry) []memory.EntryMutation {
	type identity struct {
		kind    memory.EntryKind
		content string
	}
	seen := make(map[identity]bool, len(candidates)+len(items))
	for _, item := range candidates {
		seen[identity{item.Kind, item.Content}] = true
	}
	selected := make([]memory.EntryMutation, 0, len(items))
	for _, item := range items {
		key := identity{item.Kind, item.Content}
		if item.ID == 0 && seen[key] {
			continue
		}
		selected = append(selected, item)
		seen[key] = true
	}
	return selected
}
