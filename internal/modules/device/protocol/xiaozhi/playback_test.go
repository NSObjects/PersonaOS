package xiaozhi

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio/codec/opus"
	"github.com/thesyncim/gopus"
)

func TestPlaybackMeasuresQuietRunAndTail(t *testing.T) {
	var playback Playback
	quiet := make([]byte, playbackPCMBytes)
	audible := make([]byte, playbackPCMBytes)
	for i := 0; i < len(audible); i += 2 {
		binary.LittleEndian.PutUint16(audible[i:], 800)
	}
	for _, frame := range [][]byte{audible, quiet, quiet, audible, quiet} {
		if err := playback.Write(frame, func([]byte) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	want := PlaybackActivity{Frames: 5, MaxQuietFrames: 2, TrailingQuietFrames: 1}
	if got := playback.Activity(); got != want {
		t.Fatalf("playback activity = %+v, want %+v", got, want)
	}
}

func TestPlaybackEncodesSplitPCMAndPadsFinalPacket(t *testing.T) {
	var playback Playback
	decoder, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(PlaybackRate, 1))
	if err != nil {
		t.Fatal(err)
	}
	packets := 0
	emit := func(packet []byte) error {
		t.Helper()
		d, err := opus.PacketDuration(packet)
		if err != nil || d != 60*time.Millisecond {
			t.Fatalf("packet duration = %s, err = %v, want 60ms", d, err)
		}
		n, err := decoder.DecodeInt16(packet, make([]int16, playbackSamples))
		if err != nil || n != playbackSamples {
			t.Fatalf("decoded = %d samples, err = %v, want %d", n, err, playbackSamples)
		}
		packets++
		return nil
	}
	pcm := make([]byte, playbackPCMBytes+42)
	for _, data := range [][]byte{pcm[:1], pcm[1:37], pcm[37:]} {
		if err := playback.Write(data, emit); err != nil {
			t.Fatal(err)
		}
	}
	if packets != 1 {
		t.Fatalf("packets before finish = %d, want 1", packets)
	}
	if err := playback.Finish(emit); err != nil {
		t.Fatal(err)
	}
	if packets != 2 {
		t.Fatalf("packets after finish = %d, want 2", packets)
	}
}
