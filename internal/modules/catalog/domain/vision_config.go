package domain

// Vision capture interval limits are shared by draft and publish validation.
const (
	DefaultVisionIntervalMS = 1000
	MinVisionIntervalMS     = 500
	MaxVisionIntervalMS     = 5000
)

// VisionConfig is the desired device-type camera policy. HasCamera remains
// independent hardware metadata; only a published policy can authorize capture.
type VisionConfig struct {
	Enabled    bool `json:"enabled"`
	IntervalMS int  `json:"interval_ms"`
}

// Normalize preserves the disabled zero value for historical snapshots. An
// enabled configuration without an interval uses the default. Explicit
// intervals must be valid even when the configuration is disabled.
func (v VisionConfig) Normalize() (VisionConfig, error) {
	if v.IntervalMS == 0 {
		if v.Enabled {
			v.IntervalMS = DefaultVisionIntervalMS
		}
		return v, nil
	}
	if v.IntervalMS < MinVisionIntervalMS || v.IntervalMS > MaxVisionIntervalMS {
		return VisionConfig{}, ErrInvalidCapabilityConfig
	}
	return v, nil
}

// EffectiveIntervalMS returns the default for a normalized policy whose
// interval is unset. Callers must validate the policy and authorization first.
func (v VisionConfig) EffectiveIntervalMS() int {
	if v.IntervalMS == 0 {
		return DefaultVisionIntervalMS
	}
	return v.IntervalMS
}
