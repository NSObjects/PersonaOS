package devicehttp

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/device/usecase"
)

type revokeAuthorityStore struct {
	usecase.Store
	revoke func(context.Context, int64) error
}

func (s revokeAuthorityStore) Revoke(ctx context.Context, id int64) error {
	return s.revoke(ctx, id)
}

func TestManagedRevocationHoldsAuthorityLock(t *testing.T) {
	var mu sync.Mutex
	checkLocked := func() {
		if mu.TryLock() {
			mu.Unlock()
			t.Error("credential mutation escaped authority lock")
		}
	}
	failure := errors.New("fixture revoke failure")
	for _, wantErr := range []error{nil, failure} {
		disconnected := false
		store := revokeAuthorityStore{revoke: func(context.Context, int64) error {
			checkLocked()
			return wantErr
		}}
		h := New(usecase.New(store, nil), nil).
			WithAuthorityLock(func() func() {
				mu.Lock()
				return mu.Unlock
			}).
			WithDisconnect(func(id int64) {
				checkLocked()
				if id != 1 {
					t.Errorf("disconnected device %d, want 1", id)
				}
				disconnected = true
			})
		if err := h.revoke(t.Context(), 1); !errors.Is(err, wantErr) {
			t.Fatalf("revoke error = %v, want %v", err, wantErr)
		}
		if disconnected != (wantErr == nil) {
			t.Fatal("disconnect did not follow committed revocation")
		}
		if !mu.TryLock() {
			t.Fatal("revocation leaked authority lock")
		}
		mu.Unlock()
	}
}
