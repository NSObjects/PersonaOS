package agentdemohttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

type memoryEntryHTTPStore struct {
	usecase.CoreMemoryStore
	scope memory.Scope
	after int64
	limit int
	calls int
}

func (s *memoryEntryHTTPStore) ListEntries(_ context.Context, scope memory.Scope, after int64, limit int) ([]memory.Entry, error) {
	s.scope, s.after, s.limit = scope, after, limit
	s.calls++
	return []memory.Entry{{
		ID: after + 1, Scope: scope, Revision: 1, Kind: memory.EntryGoal, Content: "制作木制书架",
		Evidence: memory.EntryEvidence{MessageID: 99, Quote: "计划做书架"},
	}}, nil
}

func TestMemoryEntryEndpointUsesAuthenticatedPublishedScope(t *testing.T) {
	store := &memoryEntryHTTPStore{}
	chat := usecase.NewChatUsecase(memoryConfigFixture{}, nil).
		WithMemory(usecase.NewMemoryService(usecase.NewCachedMemoryStore(store)))
	server := echo.New()
	Register(server.Group("/api"), New(chat, nil, nil))
	ctx := requestctx.WithUserID(t.Context(), 31)
	const route = "/api/demo/memory/7/entries"
	req := httptest.NewRequest(http.MethodGet, route+"?after_id=9007199254740993&owner_id=99&character_id=77", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"9007199254740994"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.scope != (memory.Scope{OwnerID: 31, CharacterID: 9}) || store.after != 9007199254740993 || store.limit != 17 {
		t.Fatalf("incorrect scope or page: %+v", store)
	}
	assertRejectedEntryRequests(t, server, ctx, route)
	if store.calls != 1 {
		t.Fatalf("invalid request accessed memory: %d", store.calls)
	}
}

func assertRejectedEntryRequests(t *testing.T, server *echo.Echo, ctx context.Context, route string) {
	t.Helper()
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, route, nil),
		httptest.NewRequest(http.MethodGet, route+"?after_id=-1", nil).WithContext(ctx),
		httptest.NewRequest(http.MethodGet, route+"?after_id=bad", nil).WithContext(ctx),
	} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("invalid memory entry request accepted: %s", req.URL)
		}
	}
}
