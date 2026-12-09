package domain

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestPublishedCharacterProfileIsolation(t *testing.T) {
	in := publishFixture(t)
	profile := characterProfileFixture()
	in.Character.Profile = &profile
	in.Character.Persona = ""
	in.Character.Revision = 7
	published, err := NewPublishedDeviceConfig(in)
	if err != nil {
		t.Fatal(err)
	}
	profile.Greetings[0] = ""
	profile.Examples[0].Messages[0].Content = ""
	clone := published.Clone()
	clone.Character.Profile.Examples[0].Messages[0].Content = ""
	want := characterProfileFixture()
	if published.Character.Revision != 7 || !reflect.DeepEqual(published.Character.Profile, &want) {
		t.Fatalf("profile was lost or mutated: %+v", published.Character)
	}
	raw, err := json.Marshal(published)
	if err != nil {
		t.Fatal(err)
	}
	var decoded PublishedDeviceConfig
	if err := json.Unmarshal(raw, &decoded); err != nil || !reflect.DeepEqual(decoded.Character, published.Character) {
		t.Fatalf("profile snapshot round trip = %+v, %v", decoded.Character, err)
	}
}

func TestPublishedCharacterProfileRejectsInvalidVersion(t *testing.T) {
	in := publishFixture(t)
	profile := characterProfileFixture()
	profile.SchemaVersion++
	in.Character.Profile = &profile
	if _, err := NewPublishedDeviceConfig(in); !errors.Is(err, ErrInvalidPublishedConfig) {
		t.Fatalf("invalid profile publication error = %v", err)
	}
	var decoded PublishedDeviceConfig
	for _, raw := range []string{
		`{"character":{"profile":{"schema_version":2,"identity":"x"}}}`,
		`{"character":{"profile":{"schema_version":1,"identity":"x","unknown":true}}}`,
	} {
		if err := json.Unmarshal([]byte(raw), &decoded); !errors.Is(err, ErrInvalidCharacterProfile) {
			t.Fatalf("invalid snapshot decoded: %v", err)
		}
	}
}

func TestLegacyCharacterSnapshotWithoutProfile(t *testing.T) {
	var decoded PublishedDeviceConfig
	if err := json.Unmarshal([]byte(`{"character":{"id":2,"code":"hero","name":"Hero","persona":"Helpful"}}`), &decoded); err != nil {
		t.Fatal(err)
	}
	value, err := decoded.Character.Normalize()
	if err != nil || value.Profile != nil || value.Revision != 0 || value.Persona != "Helpful" {
		t.Fatalf("legacy character = %+v, %v", value, err)
	}
}
