package xiaozhi

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestCapturePreservesRawPackets(t *testing.T) {
	c, err := NewCapture(0)
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.Headers()
	if err != nil || !bytes.Contains(head, []byte("OpusHead")) || !bytes.Contains(head, []byte("OpusTags")) {
		t.Fatalf("invalid Ogg headers: %v", err)
	}
	// SILK 60ms framing fixture; checks transport, not decoded speech quality.
	packet := []byte{0x18, 0x01, 0x02}
	for i := 1; i <= 3; i++ {
		page, err := c.Packet(packet)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasSuffix(page, packet) || binary.LittleEndian.Uint64(page[6:14]) != uint64(i)*2880 {
			t.Fatalf("packet %d payload or granule changed", i)
		}
	}
	if _, err := c.Packet([]byte{0x98, 0x01}); err == nil {
		t.Fatal("accepted a 20ms packet on 60ms uplink")
	}
	end, err := c.Finish()
	if err != nil || len(end) != 27 || end[5]&4 == 0 {
		t.Fatalf("missing EOS: %v", err)
	}
	if _, err := c.Packet(packet); err == nil {
		t.Fatal("accepted a packet after EOS")
	}
}

func TestCaptureAcceptsSixtyMillisecondVBRPacket(t *testing.T) {
	capture, err := NewCapture(0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := capture.Headers(); err != nil {
		t.Fatal(err)
	}
	// Code 3 has the size table for the first two frames before the payload.
	packet := []byte{0x9b, 0x83, 0x01, 0x02, 0xaa, 0xbb, 0xcc, 0xdd}
	page, err := capture.Packet(packet)
	if err != nil || !bytes.HasSuffix(page, packet) {
		t.Fatalf("60ms VBR capture: got page %x and error %v, want the original packet", page, err)
	}
}
