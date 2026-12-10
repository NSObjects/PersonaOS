package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

// A lease exists only while turns are active in one process. Replacing its
// map entry on a successful clear invalidates all earlier turns in that scope.
type memoryTurnLease struct {
	active int
}

// The session owns this one-shot decision. Closing done publishes committed
// to every admitted writer; an unsuccessful or unwound turn leaves it false.
type memoryTurnDelivery struct {
	done      chan struct{}
	committed bool
}

func (s *MemoryService) beginTurn(scope memory.Scope) *memoryTurnLease {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending[scope] < 0 {
		return nil
	}
	lease := s.turns[scope]
	if lease == nil {
		lease = &memoryTurnLease{}
		s.turns[scope] = lease
	}
	lease.active++
	return lease
}

func (s *MemoryService) endTurn(scope memory.Scope, lease *memoryTurnLease) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turns[scope] != lease {
		return
	}
	lease.active--
	if lease.active == 0 {
		delete(s.turns, scope)
	}
}

// Capture admission before recall, and retain it through text or voice
// completion. The existing scoped queue still serializes admitted writes.
func (u *ChatUsecase) beginMemoryTurn(ctx context.Context, in *ChatInput, characterID int64) func() {
	noop := func() {}
	if !in.Remember || u.memory == nil {
		return noop
	}
	owner := requestctx.GetUserID(ctx)
	if owner <= 0 {
		return noop // recallMemory retains its existing authentication error.
	}
	scope := memory.Scope{OwnerID: owner, CharacterID: characterID}
	lease := u.memory.beginTurn(scope)
	if lease == nil {
		in.Remember = false
		return noop
	}
	in.memoryLease = lease
	return func() { u.memory.endTurn(scope, lease) }
}
