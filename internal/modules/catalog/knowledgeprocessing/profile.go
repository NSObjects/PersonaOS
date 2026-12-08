package knowledgeprocessing

import "fmt"

// Profile identifies the processing strategy and its exact configuration.
// Unknown strategy versions must not silently fall back to a newer algorithm.
type Profile struct {
	Strategy string `json:"strategy"`
	Config   Config `json:"config"`
}

// DefaultProfile returns the current text processing strategy and settings.
func DefaultProfile() Profile {
	return Profile{Strategy: processingID, Config: DefaultConfig()}
}

// Validate checks that the archived strategy can still be executed.
func (p Profile) Validate() error {
	if p.Strategy != processingID {
		return fmt.Errorf("unsupported knowledge processing strategy %q", p.Strategy)
	}
	return p.Config.Validate()
}
