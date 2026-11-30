package usecase

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"

	"github.com/NSObjects/go-speech/asr"
	volcasr "github.com/NSObjects/go-speech/asr/providers/volcengine"
)

const maxSpeechPerceptionSegments = 32

// SpeechRecognition carries the final transcript and optional turn-local
// observations. Provider-native payloads and partial hypotheses are excluded.
type SpeechRecognition struct {
	Text       string             `json:"text"`
	Perception []SpeechPerception `json:"perception,omitempty"`
}

// SpeechPerception describes a provider estimate, not a verified emotion.
// Missing numbers remain nil; an observed zero is not missing.
type SpeechPerception struct {
	Emotion    string   `json:"emotion,omitempty"`
	SpeechRate *float64 `json:"speech_rate,omitempty"`
	VolumeDB   *float64 `json:"volume_db,omitempty"`
}

func recognitionOptions(client asr.StreamRecognizer) asr.Options {
	capable, ok := client.(asr.CapabilityProvider)
	if !ok || capable.Capabilities().Provider != "volcengine" {
		return asr.Options{}
	}
	on, off := true, false
	return asr.Options{UtteranceDetails: true, Provider: volcasr.Options{
		EnableEmotionDetection: &on, ShowSpeechRate: &on, ShowVolume: &on,
		EnableNonStream: &off,
	}}
}

type speechPerceptionCollector struct {
	segments []SpeechPerception
	byID     map[string]int
}

func (c *speechPerceptionCollector) accept(event asr.Event) {
	u := event.Utterance
	if u == nil {
		return
	}
	if event.Type == asr.EventUtteranceUpdate {
		if index, ok := c.byID[u.ID]; ok && u.ID != "" {
			c.segments[index].merge(u)
		}
		return
	}
	if event.Type != asr.EventFinal || len(c.segments) >= maxSpeechPerceptionSegments {
		return
	}
	if index, ok := c.byID[u.ID]; ok && u.ID != "" {
		c.segments[index].merge(u)
		return
	}
	var segment SpeechPerception
	segment.merge(u)
	if u.ID != "" {
		if c.byID == nil {
			c.byID = make(map[string]int)
		}
		c.byID[u.ID] = len(c.segments)
	}
	c.segments = append(c.segments, segment)
}

func (p *SpeechPerception) merge(u *asr.Utterance) {
	if emotion := strings.TrimSpace(u.Emotion); emotion != "" && len(emotion) <= 48 {
		p.Emotion = emotion
	}
	if v := finiteSpeechValue(u.SpeechRate); v != nil && *v >= 0 {
		p.SpeechRate = v
	}
	if v := finiteSpeechValue(u.VolumeDB); v != nil {
		p.VolumeDB = v
	}
}

func finiteSpeechValue(value *float64) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return nil
	}
	copied := *value
	return &copied
}

func (c *speechPerceptionCollector) result() []SpeechPerception {
	var out []SpeechPerception
	for _, segment := range c.segments {
		if segment.Emotion != "" || segment.SpeechRate != nil || segment.VolumeDB != nil {
			out = append(out, segment)
		}
	}
	return out
}

func receiveASR(ctx context.Context, stream asr.Stream) (SpeechRecognition, error) {
	var segments []string
	var latestPartial string
	var perception speechPerceptionCollector
	for {
		event, err := stream.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return SpeechRecognition{}, err
		}
		perception.accept(event)
		text := strings.TrimSpace(event.Text)
		if text == "" {
			continue
		}
		switch event.Type {
		case asr.EventFinal:
			segments = append(segments, text)
			latestPartial = ""
		case asr.EventPartial:
			latestPartial = text
		}
	}
	if len(segments) == 0 {
		return SpeechRecognition{Text: latestPartial, Perception: perception.result()}, nil
	}
	return SpeechRecognition{Text: strings.Join(segments, ""), Perception: perception.result()}, nil
}
