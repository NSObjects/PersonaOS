package contextregistry

import (
	"reflect"
	"testing"
)

func TestSnapshotSourceAndScopePolicy(t *testing.T) {
	s := NewSnapshot("memory", "actions", "speech")
	memory := Entry{SourceMemory, ScopeOwnerCharacter, "memory"}
	actions := Entry{SourceDeviceActions, ScopeDeviceConnection, "actions"}
	perception := Entry{SourcePerception, ScopeTurn, "speech"}
	if got := s.Legacy(); !reflect.DeepEqual(got, []Entry{memory, actions, perception}) {
		t.Fatalf("legacy order: %+v", got)
	}
	if got := s.Structured(); !reflect.DeepEqual(got, []Entry{actions, perception, memory}) {
		t.Fatalf("structured order: %+v", got)
	}
}

func TestSnapshotEmptyAndDetached(t *testing.T) {
	var empty Snapshot
	if len(empty.Legacy()) != 0 || len(empty.Structured()) != 0 {
		t.Fatal("zero snapshot contains entries")
	}
	s := NewSnapshot("", "actions", "")
	got := s.Structured()
	if len(got) != 1 {
		t.Fatalf("empty sources included: %+v", got)
	}
	got[0].Text = "changed"
	if again := s.Legacy(); len(again) != 1 || again[0].Text != "actions" {
		t.Fatalf("snapshot mutated: %+v", again)
	}
}
