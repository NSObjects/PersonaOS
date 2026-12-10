package usecase

// conversationCharacterBinding is private to one reserved turn. The session
// supplies the previous committed character, and the reply runtime records
// the actual pinned character. Neither value comes from the client. The
// runtime resolves it before model execution; the session reads it only
// after the synchronous reply runtime and delivery have finished.
type conversationCharacterBinding struct {
	previous int64
	current  int64
	resolved bool
}

// bindConversationCharacter keeps the existing history for a re-published
// revision of the same character, but never injects another character's
// completed exchanges into the new role. Direct non-session callers retain
// their existing history contract.
func bindConversationCharacter(in ChatInput, characterID int64) ChatInput {
	binding := in.characterBinding
	if binding == nil {
		return in
	}
	binding.current, binding.resolved = characterID, true
	if binding.previous != characterID {
		in.History = nil
	}
	return in
}

// commitCharacterHistory requires the session lock and successful terminal
// delivery. An unsuccessful role switch does not replace committed state.
func (s *conversationSession) commitCharacterHistory(in ChatInput, reply string) {
	if in.origin == TurnOriginIdleFollowUp {
		s.history = appendIdleFollowUp(s.history, reply)
		return
	}
	if binding := in.characterBinding; binding != nil && binding.resolved && s.characterID != binding.current {
		s.characterID = binding.current
		s.history = nil
	}
	s.history = AppendRecentExchange(s.history, in.Message, reply)
}
