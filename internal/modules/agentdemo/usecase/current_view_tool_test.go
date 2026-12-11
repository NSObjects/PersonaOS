package usecase

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

func TestCurrentViewNativeImage(t *testing.T) {
	jpeg := []byte{255, 216, 255, 217}
	view := &currentViewTool{revision: 3, read: func(_ context.Context, revision uint64) (vision.Frame, error) {
		if revision != 3 {
			t.Fatal("wrong pinned revision")
		}
		return vision.Frame{Revision: revision, Width: 16, Height: 16, JPEG: jpeg}, nil
	}}
	result, err := view.InvokableRun(t.Context(), &schema.ToolArgument{Text: emptyToolArguments})
	if err != nil || result == nil || len(result.Parts) != 2 {
		t.Fatal("missing native image result")
	}
	part := result.Parts[1]
	if part.Type != schema.ToolPartTypeImage || part.Image == nil || part.Image.Base64Data == nil ||
		*part.Image.Base64Data != base64.StdEncoding.EncodeToString(jpeg) || part.Image.MIMEType != "image/jpeg" {
		t.Fatal("incorrect native image content")
	}
}

func TestCurrentViewRejectsArgumentsAndUnavailableFrame(t *testing.T) {
	calls := 0
	view := &currentViewTool{revision: 3, read: func(context.Context, uint64) (vision.Frame, error) {
		calls++
		return vision.Frame{}, vision.ErrNoFrame
	}}
	for _, args := range []string{`{"device_id":7}`, "null", emptyToolArguments, ""} {
		result, err := view.InvokableRun(t.Context(), &schema.ToolArgument{Text: args})
		if err != nil || result == nil || len(result.Parts) != 1 || result.Parts[0].Type != schema.ToolPartTypeText {
			t.Fatal("expected text-only feedback")
		}
	}
	if calls != 1 {
		t.Fatalf("unexpected frame reads: %d", calls)
	}
}

func TestCurrentViewFencesCanceledRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	view := &currentViewTool{revision: 3, read: func(context.Context, uint64) (vision.Frame, error) {
		cancel()
		return vision.Frame{Revision: 3, JPEG: []byte{255}}, nil
	}}
	result, err := view.InvokableRun(ctx, &schema.ToolArgument{Text: emptyToolArguments})
	if result != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled frame escaped")
	}
}
