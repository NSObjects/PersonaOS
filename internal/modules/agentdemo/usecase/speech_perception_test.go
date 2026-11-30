package usecase

import (
	"context"
	"testing"

	"github.com/NSObjects/go-speech/asr"
)

func TestSpeechRecognitionPreservesFinalMetadataWithoutRepeatingText(t *testing.T) {
	rate, volume := 3.5, -22.0
	stream := &fakeRecognitionStream{events: []asr.Event{
		{Type: asr.EventPartial, Text: "今", Utterance: &asr.Utterance{Emotion: "partial"}},
		{Type: asr.EventFinal, Text: "今天", Utterance: &asr.Utterance{ID: "one", Emotion: "neutral"}},
		{Type: asr.EventUtteranceUpdate, Text: "今天", Utterance: &asr.Utterance{ID: "one", SpeechRate: &rate}},
		{Type: asr.EventFinal, Text: "很好", Utterance: &asr.Utterance{ID: "two", Emotion: "happy", VolumeDB: &volume}},
		{Type: asr.EventUtteranceUpdate, Utterance: &asr.Utterance{ID: "unknown", Emotion: "unknown"}},
	}}
	result, err := receiveASR(context.Background(), stream)
	if err != nil || result.Text != "今天很好" || len(result.Perception) != 2 {
		t.Fatalf("recognition=%+v err=%v", result, err)
	}
	first, second := result.Perception[0], result.Perception[1]
	if first.Emotion != "neutral" || first.SpeechRate == nil || *first.SpeechRate != rate || first.VolumeDB != nil ||
		second.Emotion != "happy" || second.VolumeDB == nil || *second.VolumeDB != volume {
		t.Fatalf("perception=%+v", result.Perception)
	}
}

func TestSpeechRecognitionDoesNotInventPerception(t *testing.T) {
	result, err := receiveASR(context.Background(), &fakeRecognitionStream{
		events: []asr.Event{{Type: asr.EventFinal, Text: streamTestMessage}},
	})
	if err != nil || result.Text != streamTestMessage || len(result.Perception) != 0 {
		t.Fatalf("recognition=%+v err=%v", result, err)
	}
}
