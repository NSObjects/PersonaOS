package usecase

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

func TestMemoryEntryPageUsesExactCursorAndAllowlist(t *testing.T) {
	scope := memory.Scope{OwnerID: 41, CharacterID: 15}
	const start = int64(9007199254740993)
	entries := make([]memory.Entry, 0, memoryEntryManagementPageSize+1)
	for i := range memoryEntryManagementPageSize + 1 {
		entries = append(entries, memory.Entry{
			ID: start + int64(i), Scope: scope, Kind: memory.EntryExperience, Revision: 1,
			Content: "用户制作了木制书架", Evidence: memory.EntryEvidence{MessageID: 999, Quote: "我做了书架"},
		})
	}
	page, err := memoryEntryPage(scope, 0, entries)
	if err != nil || len(page.Entries) != memoryEntryManagementPageSize || page.NextCursor != "9007199254741008" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	data, err := json.Marshal(page)
	if err != nil || !strings.Contains(string(data), `"id":"9007199254740993"`) || !strings.Contains(string(data), `"revision":"1"`) {
		t.Fatalf("entry identifiers lost precision: %s err=%v", data, err)
	}
	for _, forbidden := range []string{`"owner_id"`, `"character_id"`, `"MessageID"`, `"message_id"`, `"Scope"`} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("storage field leaked: %s", data)
		}
	}
}

func TestMemoryEntryPageRejectsForeignScopeAndUnorderedIDs(t *testing.T) {
	scope := memory.Scope{OwnerID: 41, CharacterID: 15}
	valid := memory.Entry{ID: 2, Scope: scope, Revision: 1}
	foreign := valid
	foreign.Scope.OwnerID++
	for _, entries := range [][]memory.Entry{{foreign}, {valid, valid}} {
		if _, err := memoryEntryPage(scope, 0, entries); err == nil {
			t.Fatal("invalid page accepted")
		}
	}
	empty, err := memoryEntryPage(scope, 0, nil)
	if err != nil || empty.Entries == nil || len(empty.Entries) != 0 || empty.NextCursor != "" {
		t.Fatalf("empty page=%+v err=%v", empty, err)
	}
}
