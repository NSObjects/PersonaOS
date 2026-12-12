package main

import (
	"encoding/json"
	"image"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	completedEvent = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":42,\"output_tokens\":5}}}\n\n"
	textEvent      = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"闪避\"}\n\n"
)

func TestReadStream(t *testing.T) {
	stream := ": heartbeat\r\n\r\n" +
		"data: {\"type\":\"response.created\"}\n\n" +
		"data: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"hidden\"}\n\n" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\" \"}\n\n" +
		textEvent + completedEvent
	var got result
	if err := readStream(strings.NewReader(stream), time.Now(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Answer != " 闪避" || got.FirstEventMS == nil || got.FirstTextMS == nil {
		t.Fatalf("unexpected answer or timing: %+v", got)
	}
	if *got.FirstEventMS > *got.FirstTextMS || *got.FirstTextMS > got.TotalMS {
		t.Fatal("invalid latency ordering")
	}
	var usage map[string]int
	if err := json.Unmarshal(got.Usage, &usage); err != nil || usage["input_tokens"] != 42 {
		t.Fatal("usage missing")
	}
}

func TestReadStreamRejectsIncomplete(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"truncated", textEvent},
		{"done without completion", textEvent + "data: [DONE]\n\n"},
		{"empty answer", completedEvent},
		{"provider error", "data: {\"type\":\"response.failed\"}\n\n"},
		{"invalid json", "data: invalid\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got result
			if err := readStream(strings.NewReader(tc.body), time.Now(), &got); err == nil {
				t.Fatal("expected stream failure")
			}
		})
	}
}

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRunRequest(t *testing.T) {
	var calls int
	client := &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		assertRequestHeaders(t, req)
		assertRequestPayload(t, req)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(textEvent + completedEvent)), Header: make(http.Header)}, nil
	})}
	got, err := run(t.Context(), client, "fixture", "fixture-model", "question", []byte{1, 2, 3}, image.Config{Width: 640, Height: 480}, "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || got.Answer != "闪避" || got.Width != 640 || got.Height != 480 || got.ImageBytes != 3 {
		t.Fatal("unexpected probe result")
	}
}

func assertRequestHeaders(t *testing.T, req *http.Request) {
	t.Helper()
	if req.Method != http.MethodPost || req.URL.String() != endpoint {
		t.Fatal("unexpected endpoint")
	}
	if req.Header.Get("Authorization") != "Bearer fixture" || req.Header.Get("Accept") != "text/event-stream" {
		t.Fatal("unexpected headers")
	}
}

func assertRequestPayload(t *testing.T, req *http.Request) {
	t.Helper()
	var wire struct {
		Model    string            `json:"model"`
		Stream   bool              `json:"stream"`
		Store    *bool             `json:"store"`
		Thinking map[string]string `json:"thinking"`
		Input    []struct {
			Role    string              `json:"role"`
			Content []map[string]string `json:"content"`
		} `json:"input"`
	}
	if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
		t.Fatal(err)
	}
	if err := req.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if wire.Model != "fixture-model" || !wire.Stream || wire.Store == nil || *wire.Store || wire.Thinking[typeKey] != "disabled" {
		t.Fatal("unexpected model options")
	}
	if len(wire.Input) != 1 || wire.Input[0].Role != "user" || len(wire.Input[0].Content) != 2 {
		t.Fatal("unexpected input structure")
	}
	parts := wire.Input[0].Content
	if parts[0][typeKey] != "input_image" || parts[0]["image_url"] != "data:image/jpeg;base64,AQID" {
		t.Fatal("image payload mismatch")
	}
	if parts[1][typeKey] != "input_text" || parts[1]["text"] != "question" {
		t.Fatal("text payload mismatch")
	}
}
