package devicehttp

import (
	"context"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

// Bind the negotiated socket, never the voice conversation or a model argument.
func (h *SocketHandler) deviceViewReader(id int64, session string) agent.ViewReader {
	return func(ctx context.Context, revision uint64, copyImage bool) (agent.DeviceView, error) {
		if err := ctx.Err(); err != nil {
			return agent.DeviceView{}, err
		}
		if session == "" || revision == 0 {
			return agent.DeviceView{}, vision.ErrStale
		}
		status, data, err := h.readVision(ctx, id, session, revision, copyImage)
		if err != nil {
			return agent.DeviceView{}, err
		}
		if err := ctx.Err(); err != nil {
			return agent.DeviceView{}, err
		}
		if !status.Enabled || !status.Negotiated || !status.Online || status.Delivery == vision.SyncUnconfigured {
			return agent.DeviceView{}, vision.ErrDisabled
		}
		f := status.Frame
		return agent.DeviceView{JPEG: data, Width: f.Width, Height: f.Height, ReceivedAt: f.ReceivedAt, ExpiresAt: f.ReceivedAt.Add(vision.FrameTTL(status.IntervalMS)), Stale: !f.Fresh && f.Accepted > 0}, nil
	}
}
