package xiaozhi

import "errors"

// Limit retained idempotency records per device session. Never evict a request
// and allow its replay to mutate a later conversation. At capacity the caller
// must close the session and negotiate a fresh ID before accepting new requests.
const maxConversationRequests = 1024

// ErrConversationRequestLimit requires a new device session rather than
// forgetting old request IDs.
var ErrConversationRequestLimit = errors.New("device conversation request limit reached")

// ConversationChange tells the transport which lifecycle operation to perform
// before writing an acknowledgement. Replays never perform another operation.
type ConversationChange uint8

// Conversation lifecycle transitions; unchanged includes idempotent replays.
const (
	ConversationUnchanged ConversationChange = iota
	ConversationOpened
	ConversationClosed
)

type conversationRequest struct {
	state          string
	conversationID string
	ack            SessionControl
}

// ConversationState is owned exclusively by the device socket reader. It tracks
// wire-level identity and request idempotency, not Agent history or workers.
// The caller must complete the returned lifecycle change before sending ACK;
// if that operation fails it must close the device session.
type ConversationState struct {
	sessionID string
	current   string
	requests  map[string]conversationRequest
}

// NewConversationState creates an initially idle device session.
func NewConversationState(sessionID string) *ConversationState {
	return &ConversationState{sessionID: sessionID, requests: make(map[string]conversationRequest)}
}

// Current returns the active conversation ID, or an empty string when idle.
func (s *ConversationState) Current() string { return s.current }

// Apply accepts an already parsed start/end command. nextID is called only
// when opening a new conversation and must return a unique server-issued ID.
func (s *ConversationState) Apply(msg SessionControl, nextID func() string) (SessionControl, ConversationChange, error) {
	if s.sessionID == "" || msg.SessionID != s.sessionID ||
		msg.Type != SessionConversation || !validConversationControl(msg) {
		return SessionControl{}, ConversationUnchanged, ErrInvalidControl
	}
	if previous, ok := s.requests[msg.RequestID]; ok {
		if previous.state != msg.State || previous.conversationID != msg.ConversationID {
			return SessionControl{}, ConversationUnchanged, ErrInvalidControl
		}
		return previous.ack, ConversationUnchanged, nil
	}
	if len(s.requests) >= maxConversationRequests {
		return SessionControl{}, ConversationUnchanged, ErrConversationRequestLimit
	}
	ack, change, err := s.transition(msg, nextID)
	if err != nil {
		return SessionControl{}, ConversationUnchanged, err
	}
	s.requests[msg.RequestID] = conversationRequest{
		state: msg.State, conversationID: msg.ConversationID, ack: ack,
	}
	return ack, change, nil
}

func (s *ConversationState) transition(msg SessionControl, nextID func() string) (SessionControl, ConversationChange, error) {
	ack := msg
	if msg.State == SessionEnd {
		ack.State = SessionEnded
		if s.current == msg.ConversationID {
			s.current = ""
			return ack, ConversationClosed, nil
		}
		// An end for a different ID is already satisfied: it cannot stop
		// a newer conversation. This ACK is not proof that ID ever existed.
		return ack, ConversationUnchanged, nil
	}
	ack.State = SessionStarted
	if s.current != "" {
		ack.ConversationID = s.current
		return ack, ConversationUnchanged, nil
	}
	if nextID == nil {
		return SessionControl{}, ConversationUnchanged, ErrInvalidControl
	}
	id := nextID()
	if !validSessionIdentifier(id) {
		return SessionControl{}, ConversationUnchanged, ErrInvalidControl
	}
	s.current = id
	ack.ConversationID = id
	return ack, ConversationOpened, nil
}
