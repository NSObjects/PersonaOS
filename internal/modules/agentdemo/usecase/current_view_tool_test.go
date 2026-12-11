package usecase

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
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

func TestCurrentViewRegistration(t *testing.T) {
	read := DeviceViewReader(func(context.Context, uint64) (vision.Frame, error) {
		t.Fatal("registration must not read camera")
		return vision.Frame{}, nil
	})
	for _, tc := range []struct {
		name     string
		bound    bool
		hardware bool
		enabled  bool
		version  int64
		want     bool
	}{
		{name: "authorized", bound: true, hardware: true, enabled: true, version: 1, want: true},
		{name: "unbound", hardware: true, enabled: true, version: 1},
		{name: "no camera", bound: true, enabled: true, version: 1},
		{name: "policy off", bound: true, hardware: true, version: 1},
		{name: "unpublished", bound: true, hardware: true, enabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.bound {
				ctx = WithDeviceView(ctx, read)
			}
			active := domain.PublishedDeviceConfig{Version: tc.version}
			active.DeviceType.HasCamera = tc.hardware
			active.Capabilities.Vision.Enabled = tc.enabled
			view := newCurrentViewTool(ctx, active)
			if (view != nil) != tc.want {
				t.Fatalf("unexpected registration: %v", view != nil)
			}
		})
	}
}
