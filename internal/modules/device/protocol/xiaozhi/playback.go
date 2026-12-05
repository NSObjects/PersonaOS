package xiaozhi

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/thesyncim/gopus"
)

// PlaybackRate and PlaybackFrameDuration are the decoder settings in server hello.
const (
	PlaybackRate          = 24000
	PlaybackFrameDuration = 60
	playbackSamples       = PlaybackRate * PlaybackFrameDuration / 1000
	playbackPCMBytes      = playbackSamples * 2
	playbackBitrate       = 24000
	playbackQuietRMS      = 100 // Roughly -50 dBFS for signed 16-bit PCM.
)

// ErrInvalidPlayback indicates malformed or incompatible device playback audio.
var ErrInvalidPlayback = errors.New("invalid device playback stream")

// Playback encodes mono PCM16LE as individually decodable 60ms raw Opus packets.
type Playback struct {
	encoder *gopus.Encoder
	pending [playbackPCMBytes]byte
	used    int
	samples [playbackSamples]int16
	frames  int
	quiet   int
	longest int
}

// PlaybackActivity summarizes the source PCM measured in complete Opus frames.
type PlaybackActivity struct {
	Frames              int
	MaxQuietFrames      int
	TrailingQuietFrames int
}

// Activity reports quiet runs without retaining their PCM or content.
func (p *Playback) Activity() PlaybackActivity {
	return PlaybackActivity{Frames: p.frames, MaxQuietFrames: p.longest, TrailingQuietFrames: p.quiet}
}

// Write accepts arbitrarily split PCM, including chunks split between sample bytes.
func (p *Playback) Write(data []byte, emit func([]byte) error) error {
	for len(data) > 0 {
		n := copy(p.pending[p.used:], data)
		p.used += n
		data = data[n:]
		if p.used == len(p.pending) {
			if err := p.encode(emit); err != nil {
				return err
			}
		}
	}
	return nil
}

// Finish pads the last partial frame with silence at the end of the reply.
func (p *Playback) Finish(emit func([]byte) error) error {
	if p.used == 0 {
		return nil
	}
	if p.used%2 != 0 {
		return fmt.Errorf("%w: incomplete PCM sample", ErrInvalidPlayback)
	}
	clear(p.pending[p.used:])
	return p.encode(emit)
}

func (p *Playback) encode(emit func([]byte) error) error {
	if p.encoder == nil {
		encoder, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: PlaybackRate, Channels: 1, Application: gopus.ApplicationAudio})
		if err != nil {
			return fmt.Errorf("initialize device Opus encoder: %w", err)
		}
		if err := encoder.SetFrameSize(playbackSamples); err != nil {
			return fmt.Errorf("set device Opus frame size: %w", err)
		}
		if err := encoder.SetBitrate(playbackBitrate); err != nil {
			return fmt.Errorf("set device Opus bitrate: %w", err)
		}
		p.encoder = encoder
	}
	var energy int64
	for i := range p.samples {
		sample := int16(binary.LittleEndian.Uint16(p.pending[i*2:]))
		p.samples[i] = sample
		energy += int64(sample) * int64(sample)
	}
	packet, err := p.encoder.EncodeInt16Slice(p.samples[:])
	if err != nil {
		return fmt.Errorf("encode device Opus packet: %w", err)
	}
	p.used = 0
	if err := emit(packet); err != nil {
		return err
	}
	p.frames++
	if energy < playbackSamples*playbackQuietRMS*playbackQuietRMS {
		p.quiet++
		p.longest = max(p.longest, p.quiet)
	} else {
		p.quiet = 0
	}
	return nil
}
