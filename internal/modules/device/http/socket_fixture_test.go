package devicehttp

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/labstack/echo/v5"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const (
	fixtureFrames     = 60
	fixtureFrameBytes = xiaozhi.PlaybackRate * xiaozhi.PlaybackFrameDuration * 2 / 1000
	fixtureMACEnv     = "PERSONAOS_TEST_DEVICE_FIXTURE_MAC"
	fixtureAddrEnv    = "PERSONAOS_TEST_DEVICE_FIXTURE_ADDR"
	fixturePCMEnv     = "PERSONAOS_TEST_DEVICE_FIXTURE_PCM"
	fixtureMaxBytes   = 30 * xiaozhi.PlaybackRate * 2
)

// An audible, moderate-amplitude 440 Hz tone, 3.6 seconds long. Fade the
// ends to avoid clicks caused by the fixture itself rather than playback.
func fixedPlaybackPCM() []byte {
	pcm := make([]byte, fixtureFrames*fixtureFrameBytes)
	samples := len(pcm) / 2
	fade := xiaozhi.PlaybackRate / 50
	for i := range samples {
		gain := min(1.0, float64(min(i, samples-1-i))/float64(fade))
		sample := int16(3000 * gain * math.Sin(2*math.Pi*440*float64(i)/xiaozhi.PlaybackRate))
		binary.LittleEndian.PutUint16(pcm[2*i:], uint16(sample))
	}
	return pcm
}

func fixtureReply(pcm []byte) deviceReply {
	return func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: xiaozhi.PlaybackRate, Channels: 1}
		for offset := 0; offset < len(pcm); offset += fixtureFrameBytes {
			if err := ctx.Err(); err != nil {
				return agent.ChatOutput{}, err
			}
			if err := emit(audio.Chunk{Format: format, Data: pcm[offset:min(offset+fixtureFrameBytes, len(pcm))]}); err != nil {
				return agent.ChatOutput{}, err
			}
		}
		return agent.ChatOutput{DeviceTypeID: in.DeviceTypeID, Reply: "fixed PCM fixture"}, nil
	}
}

func TestFixedPCMThroughDeviceSocket(t *testing.T) {
	conn := deviceTestConn(t, simulateRecognition, fixtureReply(fixedPlaybackPCM()))
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	for range fixtureFrames {
		assertTestPacket(t, conn)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

// The physical probe deliberately replies only once per process, so a
// realtime microphone cannot cause a loop of artificial recognitions.
func fixtureRecognition() deviceRecognizer {
	var used atomic.Bool
	return func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		if used.Load() {
			<-ctx.Done()
			return agent.SpeechRecognition{}, ctx.Err()
		}
		pages := 0
		err := source(ctx, func(page []byte) error {
			// Capture emits one combined header, then one page per packet,
			// and an empty EOS page. Do not inspect encoded speech content.
			if len(page) <= 27 {
				return nil
			}
			pages++
			if pages == 17 && signals.Final != nil {
				signals.Final()
			}
			return nil
		})
		if err != nil {
			return agent.SpeechRecognition{}, err
		}
		if pages < 2 || !used.CompareAndSwap(false, true) {
			return agent.SpeechRecognition{}, context.Canceled
		}
		return agent.SpeechRecognition{Text: "fixed PCM fixture"}, nil
	}
}

func loadFixturePCM(t *testing.T) []byte {
	t.Helper()
	path := os.Getenv(fixturePCMEnv)
	if path == "" {
		return fixedPlaybackPCM()
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	}()
	pcm, err := io.ReadAll(io.LimitReader(file, fixtureMaxBytes+1))
	if err != nil {
		t.Fatal(err)
	}
	if len(pcm) == 0 || len(pcm) > fixtureMaxBytes || len(pcm)%2 != 0 {
		t.Fatal("fixture must be raw 24 kHz mono PCM16LE, 1 sample to 30 seconds")
	}
	return pcm
}

func physicalFixtureHandler(t *testing.T, addr, mac string, pcm []byte) (*echo.Echo, *SocketHandler) {
	t.Helper()
	token, hash, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	device := domain.Instance{ID: 7, MAC: mac, DeviceTypeID: 2, Enabled: true, TokenHash: hash}
	handler := NewSocket(func(_ context.Context, actualMAC, secret string) (domain.Instance, error) {
		if actualMAC != device.MAC {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		if _, err := device.Authenticate(secret); err != nil {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		return device, nil
	}, func(context.Context, int64) error { return nil }).WithRecognition(fixtureRecognition()).WithReply(fixtureReply(pcm))
	e := echo.New()
	RegisterSocket(e.Group("/api"), handler)
	e.POST("/api/device/ota", func(c *echo.Context) error {
		actualMAC, err := domain.NormalizeMAC(c.Request().Header.Get(deviceIDHeader))
		if err != nil || actualMAC != mac {
			return c.NoContent(http.StatusForbidden)
		}
		c.Response().Header().Set(echo.HeaderCacheControl, cacheControlNoStore)
		ws := otaWebSocket{URL: "ws://" + addr + deviceSocketPath, Token: token, Version: xiaozhi.Version}
		if c.Request().TLS != nil && handler.visionReady() {
			ws.URL = "wss://" + addr + deviceSocketPath
			ws.DeviceSessionV2 = 1
		}
		return c.JSON(http.StatusOK, struct {
			WebSocket  otaWebSocket     `json:"websocket"`
			ServerTime map[string]int64 `json:"server_time"`
		}{WebSocket: ws, ServerTime: map[string]int64{"timestamp": time.Now().UnixMilli()}})
	})
	return e, handler
}

// TestPhysicalFixedPCM is an explicitly opted-in, LAN-only lab server.
// No database, paid provider, production credentials or production routes
// are used. Restart the test process to replay the same fixture.
func TestPhysicalFixedPCM(t *testing.T) {
	addr := os.Getenv(fixtureAddrEnv)
	if addr == "" {
		t.Skip("physical device PCM fixture is opt-in")
	}
	ip, err := netip.ParseAddrPort(addr)
	if err != nil || !ip.Addr().Is4() || !ip.Addr().IsPrivate() || ip.Port() == 0 {
		t.Fatal("fixture address must be a specific private IPv4 address and port")
	}
	mac, err := domain.NormalizeMAC(os.Getenv(fixtureMACEnv))
	if err != nil {
		t.Fatal(err)
	}
	pcm := loadFixturePCM(t)
	e, handler := physicalFixtureHandler(t, addr, mac, pcm)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: e, ReadHeaderTimeout: 5 * time.Second}
	defer func() {
		handler.Disconnect(7)
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	}()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	wantPackets := (len(pcm) + fixtureFrameBytes - 1) / fixtureFrameBytes
	t.Logf("Physical PCM fixture: OTA http://%s/api/device/ota; samples=%d; expected Opus packets=%d",
		addr, len(pcm)/2, wantPackets)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			t.Fatalf("fixture listener exited before a device reply: %v", err)
		case <-ctx.Done():
			t.Fatalf("waiting for a device reply: %v", ctx.Err())
		case <-tick.C:
			if checkPhysicalPCMTrace(t, handler.RecentTraces(7), wantPackets) {
				return
			}
		}
	}
}

func checkPhysicalPCMTrace(t *testing.T, traces []DeviceTrace, wantPackets int) bool {
	t.Helper()
	for _, trace := range traces {
		if trace.Stage != "reply" {
			continue
		}
		t.Logf("session=%s turn=%d mode=%s first_downlink_ms=%d packets=%d starves=%d duration_ms=%d",
			trace.SessionID, trace.Turn, trace.Mode, trace.FirstDownlinkMS, trace.DownlinkPackets, trace.DownlinkStarves, trace.DurationMS)
		if trace.Failure != nil || trace.DownlinkPackets != wantPackets {
			t.Fatalf("got packets=%d failure=%v, want packets=%d and no failure", trace.DownlinkPackets, trace.Failure, wantPackets)
		}
		return true
	}
	return false
}
