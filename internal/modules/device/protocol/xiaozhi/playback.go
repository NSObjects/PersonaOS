package xiaozhi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/NSObjects/go-speech/audio/codec/opus"
)

// PlaybackRate and PlaybackFrameDuration describe the fixed decoder settings
// announced in the server hello. Opus supports decoding 48kHz-coded audio at 24kHz.
const (
	PlaybackRate          = 24000
	PlaybackFrameDuration = 20
	maxOggPageBytes       = 27 + 255 + 255*255
	maxOggPacketBytes     = 64 * 1024
	oggCapturePattern     = "OggS"
)

// ErrInvalidPlayback indicates malformed or incompatible Ogg Opus output.
var ErrInvalidPlayback = errors.New("invalid device playback stream")

// Playback extracts complete packets from arbitrarily split Ogg Opus chunks.
// It accepts consecutive complete mono logical streams (Seed Flush can
// produce a new container) and never sends container headers.
type Playback struct {
	pending []byte
	packet  []byte
	serial  uint32
	nextSeq uint32
	headers int
	packets int
	started bool
	ended   bool
}

// Write consumes provider bytes and emits complete 20ms raw Opus packets.
func (p *Playback) Write(data []byte, emit func([]byte) error) error {
	if emit == nil || len(data) > 4<<20 {
		return ErrInvalidPlayback
	}
	p.pending = append(p.pending, data...)
	for len(p.pending) >= 27 {
		size, err := playbackPageSize(p.pending)
		if err != nil {
			return err
		}
		if size == 0 || len(p.pending) < size {
			break
		}
		if err := p.consumePage(p.pending[:size], emit); err != nil {
			return err
		}
		p.pending = p.pending[size:]
	}
	if len(p.pending) > maxOggPageBytes || !bytes.HasPrefix([]byte(oggCapturePattern), p.pending[:min(len(p.pending), 4)]) {
		return ErrInvalidPlayback
	}
	return nil
}

func playbackPageSize(data []byte) (int, error) {
	if !bytes.HasPrefix(data, []byte(oggCapturePattern)) || data[4] != 0 || data[5]&^byte(7) != 0 {
		return 0, ErrInvalidPlayback
	}
	n := int(data[26])
	if len(data) < 27+n {
		return 0, nil
	}
	size := 27 + n
	for _, lace := range data[27:size] {
		size += int(lace)
	}
	return size, nil
}

func (p *Playback) consumePage(page []byte, emit func([]byte) error) error {
	flags := page[5]
	serial := binary.LittleEndian.Uint32(page[14:18])
	seq := binary.LittleEndian.Uint32(page[18:22])
	if !validPageChecksum(page) {
		return fmt.Errorf("%w: page checksum", ErrInvalidPlayback)
	}
	if p.ended {
		if flags&2 == 0 || seq != 0 {
			return fmt.Errorf("%w: expected BOS after EOS", ErrInvalidPlayback)
		}
		// Start another logical stream only after a verified EOS. Recheck
		// its headers, packet duration, serial and sequence from scratch.
		p.started, p.ended = false, false
		p.headers, p.packets, p.nextSeq = 0, 0, 0
	}
	if !p.started {
		if flags&2 == 0 || seq != 0 {
			return ErrInvalidPlayback
		}
		p.started, p.serial = true, serial
	} else if flags&2 != 0 || serial != p.serial {
		return fmt.Errorf("%w: unexpected BOS or serial change before EOS", ErrInvalidPlayback)
	}
	if seq != p.nextSeq || (flags&1 != 0) != (len(p.packet) > 0) {
		return fmt.Errorf("%w: sequence or continuation mismatch", ErrInvalidPlayback)
	}
	p.nextSeq++
	segments := page[27 : 27+int(page[26])]
	body := page[27+len(segments):]
	for _, lace := range segments {
		if err := p.consumeSegment(body[:int(lace)], lace, emit); err != nil {
			return err
		}
		body = body[int(lace):]
	}
	if flags&4 != 0 {
		if len(p.packet) != 0 || p.headers != 2 || p.packets == 0 {
			return ErrInvalidPlayback
		}
		p.ended = true
	}
	return nil
}

func (p *Playback) consumeSegment(data []byte, lace byte, emit func([]byte) error) error {
	if len(p.packet)+len(data) > maxOggPacketBytes {
		return ErrInvalidPlayback
	}
	p.packet = append(p.packet, data...)
	if lace == 255 {
		return nil
	}
	packet := p.packet
	p.packet = nil
	switch p.headers {
	case 0:
		if len(packet) < 19 || !bytes.HasPrefix(packet, []byte("OpusHead")) || packet[8] != 1 || packet[9] != 1 || packet[18] != 0 {
			return ErrInvalidPlayback
		}
		p.headers++
	case 1:
		if len(packet) < 16 || !bytes.HasPrefix(packet, []byte("OpusTags")) {
			return ErrInvalidPlayback
		}
		p.headers++
	default:
		duration, err := opus.PacketDuration(packet)
		if err != nil || duration != PlaybackFrameDuration*time.Millisecond {
			return fmt.Errorf("%w: packet duration %s, expected %dms", ErrInvalidPlayback, duration, PlaybackFrameDuration)
		}
		if err := emit(packet); err != nil {
			return err
		}
		p.packets++
	}
	return nil
}

// Finish verifies that the provider did not truncate the container.
func (p *Playback) Finish() error {
	if !p.ended || len(p.pending) != 0 || len(p.packet) != 0 || p.packets == 0 {
		return fmt.Errorf("%w: incomplete Ogg stream at EOF", ErrInvalidPlayback)
	}
	return nil
}

// Ogg uses an unreflected CRC-32 with polynomial 0x04c11db7 and a zero seed.
func validPageChecksum(page []byte) bool {
	var crc uint32
	for i, value := range page {
		if i >= 22 && i < 26 {
			value = 0
		}
		crc ^= uint32(value) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = (crc << 1) ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	return crc == binary.LittleEndian.Uint32(page[22:26])
}
