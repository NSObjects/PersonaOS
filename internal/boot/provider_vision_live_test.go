package boot

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
)

// TestLiveCameraColors exercises the real streamed Agent only on explicit opt-in.
// Synthetic images, no device credentials, no production history or retries.
func TestLiveCameraColors(t *testing.T) {
	if os.Getenv("PERSONAOS_LIVE_VISION") != "1" {
		t.Skip("paid Responses camera acceptance")
	}
	name := os.Getenv(probeLLMModelEnv)
	if cameraProvider(name, os.Getenv(probeLLMBaseURLEnv)) == "" || os.Getenv(probeLLMAPIKeyEnv) == "" {
		t.Fatal("expected configured camera model and key")
	}
	for _, sample := range []struct {
		want string
		fill color.RGBA
	}{
		{"红色", color.RGBA{R: 255, A: 255}},
		{"绿色", color.RGBA{G: 255, A: 255}},
		{"蓝色", color.RGBA{B: 255, A: 255}},
		{"白色", color.RGBA{R: 255, G: 255, B: 255, A: 255}},
		{"黑色", color.RGBA{A: 255}},
	} {
		t.Run(sample.want, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, 256, 256))
			draw.Draw(img, img.Bounds(), image.NewUniform(sample.fill), image.Point{}, draw.Src)
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, img, nil); err != nil {
				t.Fatal(err)
			}
			checkCameraColor(t, name, sample.want, buf.Bytes())
		})
	}
}

func checkCameraColor(t *testing.T, name, want string, jpegData []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	var reads, tokens, first atomic.Int64
	ctx = agent.WithDeviceReplyProgress(ctx, nil)
	ctx = agent.WithDeviceView(ctx, func(_ context.Context, _ uint64, copyImage bool) (agent.DeviceView, error) {
		if !copyImage {
			return agent.DeviceView{}, nil
		}
		reads.Add(1)
		now := time.Now()
		return agent.DeviceView{JPEG: jpegData, Width: 256, Height: 256, ReceivedAt: now, ExpiresAt: now.Add(3 * time.Second)}, nil
	})
	chat, err := agent.NewChatUsecase(cameraConfig{}, nil).WithRuntimeResolver(func(ctx context.Context) (agent.ChatRuntime, error) {
		mdl, extra, err := configuredChatModel(ctx, os.Getenv)
		return agent.ChatRuntime{Model: mdl, ModelOptions: extra, VisionProvider: cameraProvider(name, os.Getenv(probeLLMBaseURLEnv)), Tools: agent.NewToolRegistry(nil)}, err
	}).Snapshot(ctx)
	if err != nil {
		t.Fatalf("configure model: %T", err)
	}
	ctx = agent.WithExecutionObserver(ctx, func(e agent.ExecutionEvent) {
		if e.Usage != nil {
			tokens.Add(int64(e.Usage.TotalTokens))
		}
	})
	start := time.Now()
	ctx = agent.WithReplyObserver(ctx, func(s string) {
		if strings.TrimSpace(s) != "" {
			first.CompareAndSwap(0, time.Since(start).Nanoseconds())
		}
	})
	reply, err := chat.Chat(ctx, agent.ChatInput{DeviceTypeID: 1, Message: "摄像头当前画面是什么颜色？只回答两个汉字，包含色字。"})
	correct := strings.Trim(reply.Reply, " 。！\n") == want
	t.Logf("Responses provider=%s model=%s reads=%d correct=%t first_text=%v elapsed=%v total_tokens_if_reported=%d error_type=%T", cameraProvider(name, os.Getenv(probeLLMBaseURLEnv)), name, reads.Load(), correct, time.Duration(first.Load()), time.Since(start), tokens.Load(), err)
	if err != nil || !correct || reads.Load() != 1 || first.Load() == 0 {
		t.Error("want one camera read and matching streamed color")
	}
}
