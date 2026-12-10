package domain

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestVisionConfigNormalize(t *testing.T) {
	for _, tc := range []struct {
		name    string
		config  VisionConfig
		want    VisionConfig
		wantErr bool
	}{
		{name: "legacy zero"},
		{name: "enabled default", config: VisionConfig{Enabled: true}, want: VisionConfig{Enabled: true, IntervalMS: DefaultVisionIntervalMS}},
		{name: "minimum", config: VisionConfig{Enabled: true, IntervalMS: MinVisionIntervalMS}, want: VisionConfig{Enabled: true, IntervalMS: MinVisionIntervalMS}},
		{name: "disabled explicit", config: VisionConfig{IntervalMS: MaxVisionIntervalMS}, want: VisionConfig{IntervalMS: MaxVisionIntervalMS}},
		{name: "below minimum", config: VisionConfig{Enabled: true, IntervalMS: MinVisionIntervalMS - 1}, wantErr: true},
		{name: "above maximum", config: VisionConfig{IntervalMS: MaxVisionIntervalMS + 1}, wantErr: true},
		{name: "negative", config: VisionConfig{IntervalMS: -1}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.config.Normalize()
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidCapabilityConfig) {
					t.Fatalf("invalid policy error = %v", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("normalized policy = %+v, err=%v, want %+v", got, err, tc.want)
			}
			if got.EffectiveIntervalMS() < MinVisionIntervalMS || got.EffectiveIntervalMS() > MaxVisionIntervalMS {
				t.Fatal("effective interval outside allowed range")
			}
		})
	}
}

func TestPublishedVisionConfig(t *testing.T) {
	in := publishFixture(t)
	in.Draft.Vision = VisionConfig{Enabled: true}
	if _, err := NewPublishedDeviceConfig(in); !errors.Is(err, ErrInvalidPublishedConfig) {
		t.Fatalf("vision without camera accepted: %v", err)
	}
	in.DeviceType.HasCamera = true
	published, err := NewPublishedDeviceConfig(in)
	if err != nil {
		t.Fatal(err)
	}
	want := VisionConfig{Enabled: true, IntervalMS: DefaultVisionIntervalMS}
	if published.Capabilities.Vision != want {
		t.Fatalf("published vision = %+v, want %+v", published.Capabilities.Vision, want)
	}
	in.Draft.Vision = VisionConfig{IntervalMS: -1}
	if _, err := NewPublishedDeviceConfig(in); !errors.Is(err, ErrInvalidPublishedConfig) {
		t.Fatalf("invalid disabled vision interval accepted: %v", err)
	}
	if published.Capabilities.Vision != want {
		t.Fatal("draft mutation changed published policy")
	}
	payload, err := json.Marshal(published)
	if err != nil {
		t.Fatal(err)
	}
	var decoded PublishedDeviceConfig
	if err := json.Unmarshal(payload, &decoded); err != nil || decoded.Capabilities.Vision != want {
		t.Fatalf("snapshot round trip vision=%+v, error=%v", decoded.Capabilities.Vision, err)
	}
}

func TestLegacyVisionSnapshotDisabled(t *testing.T) {
	var snapshot PublishedDeviceConfig
	if err := json.Unmarshal([]byte(`{"version":1,"device_type":{"has_camera":true},"capabilities":{"device_type_id":3}}`), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Capabilities.Vision.Enabled || snapshot.Capabilities.Vision.EffectiveIntervalMS() != DefaultVisionIntervalMS {
		t.Fatal("legacy camera metadata implicitly enabled vision")
	}
	in := publishFixture(t)
	in.DeviceType.HasCamera = true
	published, err := NewPublishedDeviceConfig(in)
	if err != nil || published.Capabilities.Vision.Enabled {
		t.Fatalf("camera alone enabled capture: %+v, %v", published.Capabilities.Vision, err)
	}
}
