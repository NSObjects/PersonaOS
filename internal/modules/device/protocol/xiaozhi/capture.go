package xiaozhi

import (
	"errors"
	"time"

	"github.com/NSObjects/go-speech/audio/codec/opus"
)

// ErrInvalidAudio indicates a packet that does not match negotiated uplink audio.
var ErrInvalidAudio = errors.New("invalid device Opus audio")

// Capture wraps one recording in Ogg pages without decoding the Opus payload.
// A single transport reader owns this value; never reuse it across turns.
type Capture struct {
	mux *opus.OggMuxer
}

// NewCapture initializes the SDK muxer for the firmware's 16kHz mono stream.
// A zero preSkip means the encoder lookahead is not known.
func NewCapture(preSkip uint16) (*Capture, error) {
	mux, err := opus.NewOggMuxer(opus.OggConfig{Channels: 1, InputSampleRate: InputRate, PreSkip: preSkip})
	if err != nil {
		return nil, err
	}
	return &Capture{mux: mux}, nil
}

// Headers returns OpusHead and OpusTags before the first audio packet.
func (c *Capture) Headers() ([]byte, error) {
	return c.mux.Headers()
}

// Packet validates the negotiated duration and returns one complete Ogg page.
func (c *Capture) Packet(data []byte) ([]byte, error) {
	duration, err := opus.PacketDuration(data)
	if err != nil || duration != FrameDuration*time.Millisecond {
		return nil, ErrInvalidAudio
	}
	return c.mux.WritePacket(data)
}

// Finish returns the final Ogg EOS page, to send before ASR CloseSend.
func (c *Capture) Finish() ([]byte, error) {
	return c.mux.Close()
}
