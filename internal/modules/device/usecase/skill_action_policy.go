package usecase

import (
	"encoding/json"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// allowsDemoAction is the conservative, source-reviewed Demo allowlist for
// the current xiaozhi Otto adapter. Schema compatibility is not motion safety.
// Unknown hardware methods, locomotion, custom sequences and implicit motion
// parameters are not enabled. This is not a substitute for physical testing.
func allowsDemoAction(cfg catalog.DeviceActionConfig) bool {
	if cfg.Tool != "self.otto.action" || len(cfg.Arguments) != 3 {
		return false
	}
	var action string
	if json.Unmarshal(cfg.Arguments["action"], &action) != nil || (action != "hands_up" && action != "hands_down") {
		return false
	}
	direction, ok := explicitActionInt(cfg.Arguments["direction"])
	if !ok || (direction != -1 && direction != 1) {
		return false
	}
	speed, ok := explicitActionInt(cfg.Arguments["speed"])
	return ok && speed >= 1000 && speed <= 2000
}

func explicitActionInt(raw json.RawMessage) (int, bool) {
	var value int
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
		return 0, false
	}
	return value, true
}
