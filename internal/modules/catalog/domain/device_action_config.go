package domain

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"
)

var deviceActionToolPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

// DeviceActionConfig pins an administrator-approved native MCP call to one
// semantic Skill. No model output is interpolated into the method or arguments.
type DeviceActionConfig struct {
	Tool      string                     `json:"tool"`
	Arguments map[string]json.RawMessage `json:"arguments"`
}

// ParseDeviceActionConfig validates the fixed arguments. The connected
// firmware's actual input schema is checked separately before execution.
func ParseDeviceActionConfig(raw string) (DeviceActionConfig, error) {
	var cfg DeviceActionConfig
	if len(raw) == 0 || len(raw) > 4096 {
		return cfg, ErrInvalidResource
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return DeviceActionConfig{}, ErrInvalidResource
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return DeviceActionConfig{}, ErrInvalidResource
	}
	if !deviceActionToolPattern.MatchString(cfg.Tool) || cfg.Arguments == nil || len(cfg.Arguments) > 32 {
		return DeviceActionConfig{}, ErrInvalidResource
	}
	for key, value := range cfg.Arguments {
		if !toolParameterPattern.MatchString(key) || !validDeviceArgument(value) {
			return DeviceActionConfig{}, ErrInvalidResource
		}
	}
	return cfg, nil
}

func validDeviceArgument(raw json.RawMessage) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	switch value := value.(type) {
	case string:
		return len(value) <= 512 && !strings.ContainsRune(value, 0)
	case bool:
		return true
	case float64:
		var n int32
		return json.Unmarshal(raw, &n) == nil
	default:
		return false
	}
}
