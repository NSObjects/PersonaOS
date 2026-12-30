// ark-vision-probe is an opt-in, paid model capability probe, independent of Eino.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	endpoint = "https://ark.cn-beijing.volces.com/api/v3/responses"
	maxImage = 10 << 20
	typeKey  = "type"
)

type result struct {
	Model        string          `json:"model"`
	Width        int             `json:"width"`
	Height       int             `json:"height"`
	ImageBytes   int             `json:"image_bytes"`
	FirstEventMS *int64          `json:"first_event_ms"`
	FirstTextMS  *int64          `json:"first_text_ms"`
	TotalMS      int64           `json:"total_ms"`
	Answer       string          `json:"answer"`
	Usage        json.RawMessage `json:"usage,omitempty"`
}

type event struct {
	Type     string `json:"type"`
	Delta    string `json:"delta"`
	Response struct {
		Usage  json.RawMessage `json:"usage"`
		Status string          `json:"status"`
	} `json:"response"`
}

func imageInput(path string) ([]byte, image.Config, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, image.Config{}, "", err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxImage+1))
	err = errors.Join(err, f.Close())
	if err != nil {
		return nil, image.Config{}, "", err
	}
	if len(b) > maxImage {
		return nil, image.Config{}, "", errors.New("image exceeds 10 MiB")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, cfg, "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 32000000 {
		return nil, cfg, "", errors.New("unsupported dimensions")
	}
	if format != "jpeg" && format != "png" {
		return nil, cfg, "", errors.New("use JPEG or PNG")
	}
	return b, cfg, "image/" + format, nil
}

func elapsed(start time.Time) *int64 {
	ms := time.Since(start).Milliseconds()
	return &ms
}

// readStream only counts answer deltas, not reasoning or response.created.
func readStream(body io.Reader, start time.Time, out *result) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	var data []string
	var answer strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			continue
		}
		if line != "" || len(data) == 0 {
			continue
		}
		payload := strings.Join(data, "\n")
		data = data[:0]
		if payload == "[DONE]" {
			break
		}
		var e event
		if err := json.Unmarshal([]byte(payload), &e); err != nil {
			return errors.New("invalid SSE JSON event")
		}
		if out.FirstEventMS == nil {
			out.FirstEventMS = elapsed(start)
		}
		switch e.Type {
		case "response.output_text.delta":
			if out.FirstTextMS == nil && strings.TrimSpace(e.Delta) != "" {
				out.FirstTextMS = elapsed(start)
			}
			if answer.Len()+len(e.Delta) > 1<<20 {
				return errors.New("answer exceeds limit")
			}
			answer.WriteString(e.Delta)
		case "response.completed":
			if e.Response.Status != "" && e.Response.Status != "completed" {
				return errors.New("response not completed")
			}
			out.Answer = answer.String()
			out.Usage = e.Response.Usage
			out.TotalMS = *elapsed(start)
			if out.FirstTextMS == nil {
				return errors.New("empty answer")
			}
			return nil
		case "error", "response.failed", "response.incomplete":
			return fmt.Errorf("provider stream terminated: %s", e.Type)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("stream ended without response.completed")
}

func run(ctx context.Context, client *http.Client, key, model, question string, b []byte, cfg image.Config, mime string) (result, error) {
	out := result{Model: model, Width: cfg.Width, Height: cfg.Height, ImageBytes: len(b)}
	payload, err := json.Marshal(map[string]any{
		"model":             model,
		"stream":            true,
		"store":             false,
		"thinking":          map[string]string{typeKey: "disabled"},
		"max_output_tokens": 1024,
		"input": []any{map[string]any{"role": "user", "content": []any{
			map[string]string{typeKey: "input_image", "image_url": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)},
			map[string]string{typeKey: "input_text", "text": question},
		}}},
	})
	if err != nil {
		return out, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return out, err
	}
	if resp.StatusCode != http.StatusOK {
		return out, errors.Join(fmt.Errorf("ark HTTP %d", resp.StatusCode), resp.Body.Close())
	}
	err = readStream(resp.Body, start, &out)
	return out, errors.Join(err, resp.Body.Close())
}

func main() {
	path := flag.String("image", "", "local JPEG/PNG game screenshot")
	model := flag.String("model", "", "enabled Ark model or endpoint ID")
	question := flag.String("question", "根据当前游戏画面，说明可确认的战斗状态，并给出一条可执行的战术建议。区分可见事实和推测，无法确认的内容不要编造。", "question")
	flag.Parse()
	key := os.Getenv("ARK_API_KEY")
	if *path == "" || *model == "" || key == "" {
		fmt.Fprintln(os.Stderr, "require -image, -model and ARK_API_KEY; this sends one paid request")
		os.Exit(2)
	}
	b, cfg, mime, err := imageInput(*path)
	if err != nil {
		fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	out, err := run(ctx, client, key, *model, *question, b, cfg, mime)
	if err != nil {
		fail(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
