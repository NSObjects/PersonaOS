package xiaozhi

import (
	"errors"
	"strconv"
	"testing"
)

const (
	conversationTestSession = "session-conversation"
	conversationTestFirst   = "conversation-first"
	conversationTestSecond  = "conversation-second"
)

func conversationCommand(state, requestID, conversationID string) SessionControl {
	return SessionControl{
		Type: SessionConversation, State: state, SessionID: conversationTestSession,
		RequestID: requestID, ConversationID: conversationID,
	}
}

func assertConversationChange(
	t *testing.T, s *ConversationState, msg SessionControl, nextID func() string,
	wantState, wantID string, wantChange ConversationChange,
) {
	t.Helper()
	ack, change, err := s.Apply(msg, nextID)
	if err != nil || change != wantChange || ack.State != wantState ||
		ack.ConversationID != wantID || ack.RequestID != msg.RequestID ||
		ack.Type != SessionConversation || ack.SessionID != msg.SessionID {
		t.Fatalf("ack=%+v change=%v err=%v, want %s/%s/%v", ack, change, err, wantState, wantID, wantChange)
	}
}

func TestConversationStateReplayAndIsolation(t *testing.T) {
	s := NewConversationState(conversationTestSession)
	start := conversationCommand(SessionStart, "start-1", "")
	end := conversationCommand(SessionEnd, "end-1", conversationTestFirst)
	assertConversationChange(t, s, start, func() string { return conversationTestFirst },
		SessionStarted, conversationTestFirst, ConversationOpened)
	assertConversationChange(t, s, start, nil, SessionStarted, conversationTestFirst, ConversationUnchanged)
	assertConversationChange(t, s, conversationCommand(SessionStart, "another-start", ""), nil,
		SessionStarted, conversationTestFirst, ConversationUnchanged)
	assertConversationChange(t, s, end, nil, SessionEnded, conversationTestFirst, ConversationClosed)
	if s.Current() != "" {
		t.Fatal("ended conversation still active")
	}
	assertConversationChange(t, s, conversationCommand(SessionStart, "start-2", ""),
		func() string { return conversationTestSecond }, SessionStarted, conversationTestSecond, ConversationOpened)
	assertConversationChange(t, s, start, nil, SessionStarted, conversationTestFirst, ConversationUnchanged)
	assertConversationChange(t, s, end, nil, SessionEnded, conversationTestFirst, ConversationUnchanged)
	assertConversationChange(t, s, conversationCommand(SessionEnd, "late-end", conversationTestFirst), nil,
		SessionEnded, conversationTestFirst, ConversationUnchanged)
	if s.Current() != conversationTestSecond {
		t.Fatal("old request changed active conversation")
	}
}

func TestConversationStateRejectsConflictingRequests(t *testing.T) {
	s := NewConversationState(conversationTestSession)
	start := conversationCommand(SessionStart, "request", "")
	assertConversationChange(t, s, start, func() string { return conversationTestFirst },
		SessionStarted, conversationTestFirst, ConversationOpened)
	foreign := start
	foreign.SessionID = "foreign"
	for _, msg := range []SessionControl{foreign, conversationCommand(SessionEnd, start.RequestID, conversationTestFirst)} {
		if _, _, err := s.Apply(msg, nil); !errors.Is(err, ErrInvalidControl) {
			t.Fatalf("invalid command accepted: %+v, %v", msg, err)
		}
	}
	if s.Current() != conversationTestFirst {
		t.Fatal("invalid command mutated conversation")
	}
}

func TestConversationStateBoundedRequests(t *testing.T) {
	s := NewConversationState(conversationTestSession)
	start := conversationCommand(SessionStart, "initial", "")
	assertConversationChange(t, s, start, func() string { return conversationTestFirst },
		SessionStarted, conversationTestFirst, ConversationOpened)
	for i := 1; i < maxConversationRequests; i++ {
		msg := conversationCommand(SessionStart, "request-"+strconv.Itoa(i), "")
		assertConversationChange(t, s, msg, nil, SessionStarted, conversationTestFirst, ConversationUnchanged)
	}
	end := conversationCommand(SessionEnd, "new-end", conversationTestFirst)
	if _, _, err := s.Apply(end, nil); !errors.Is(err, ErrConversationRequestLimit) {
		t.Fatalf("request limit error = %v", err)
	}
	assertConversationChange(t, s, start, nil, SessionStarted, conversationTestFirst, ConversationUnchanged)
	if s.Current() != conversationTestFirst {
		t.Fatal("request overflow mutated conversation")
	}
}

func TestConversationStateInvalidGeneratedID(t *testing.T) {
	s := NewConversationState(conversationTestSession)
	start := conversationCommand(SessionStart, "start", "")
	if _, _, err := s.Apply(start, func() string { return "bad id" }); !errors.Is(err, ErrInvalidControl) {
		t.Fatalf("invalid generated ID accepted: %v", err)
	}
	if s.Current() != "" {
		t.Fatal("invalid generated ID changed state")
	}
	assertConversationChange(t, s, start, func() string { return conversationTestFirst },
		SessionStarted, conversationTestFirst, ConversationOpened)
}
