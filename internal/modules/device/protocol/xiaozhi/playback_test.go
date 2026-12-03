package xiaozhi

import (
	"bytes"
	"testing"

	"github.com/NSObjects/go-speech/audio/codec/opus"
)

func makePlaybackFixture(t *testing.T, packet []byte) []byte {
	t.Helper()
	mux, err := opus.NewOggMuxer(opus.OggConfig{Channels: 1, InputSampleRate: 48000})
	if err != nil {
		t.Fatal(err)
	}
	data, err := mux.Headers()
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		page, err := mux.WritePacket(packet)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, page...)
	}
	end, err := mux.Close()
	if err != nil {
		t.Fatal(err)
	}
	return append(data, end...)
}

func TestPlaybackExtractsPacketsAcrossChunks(t *testing.T) {
	packet := append([]byte{0x98}, bytes.Repeat([]byte{1}, 300)...)
	data := makePlaybackFixture(t, packet)
	for _, size := range []int{1, 17, 255, 4096} {
		var playback Playback
		count := 0
		for start := 0; start < len(data); start += size {
			end := min(start+size, len(data))
			err := playback.Write(data[start:end], func(got []byte) error {
				if !bytes.Equal(packet, got) {
					t.Fatal("Opus packet changed")
				}
				count++
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := playback.Finish(); err != nil || count != 3 {
			t.Fatalf("chunk size %d: packet count %d, error %v", size, count, err)
		}
	}
}

func TestPlaybackRejectsInvalidOutput(t *testing.T) {
	valid := makePlaybackFixture(t, []byte{0x98, 1})
	corrupted := bytes.Clone(valid)
	corrupted[22] ^= 1
	for _, data := range [][]byte{corrupted, makePlaybackFixture(t, []byte{0x18, 1}), append(bytes.Clone(valid), 1)} {
		var playback Playback
		if err := playback.Write(data, func([]byte) error { return nil }); err == nil {
			t.Fatal("accepted invalid playback")
		}
	}
	var playback Playback
	if err := playback.Write(valid[:len(valid)-1], func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := playback.Finish(); err == nil {
		t.Fatal("accepted truncated Ogg stream")
	}
}
