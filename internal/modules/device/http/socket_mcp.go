package devicehttp

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

type mcpDirectory struct {
	tools map[string]xiaozhi.MCPTool
}

func (s *deviceCaptureSession) startMCP() bool {
	d, request, err := xiaozhi.StartMCPDiscovery(s.sessionID, time.Now())
	if err != nil {
		return false
	}
	s.mcp = d
	return s.writeMCP(request) == nil
}

func (s *deviceCaptureSession) writeMCP(request xiaozhi.MCPRequest) error {
	return s.writeJSON(request)
}

// MCP negotiation runs on the socket reader. It cannot block waiting for a
// device response, and it never starts an Agent turn or a motion.
func (s *deviceCaptureSession) handleMCP(data []byte) bool {
	reply, err := xiaozhi.ParseMCPResponse(data, s.sessionID)
	if errors.Is(err, xiaozhi.ErrInvalidMCPPayload) {
		// Never correlate a malformed payload with a pending action or publish
		// capabilities. Its outstanding request expires normally.
		log.Debug().Int64("device_id", s.deviceID).Msg("discard invalid MCP response payload")
		return true
	}
	if err != nil {
		return false
	}
	s.mcpCalls.Resolve(reply, time.Now())
	requests, err := s.mcp.Advance(reply, time.Now())
	if err != nil {
		log.Debug().Err(err).Int64("device_id", s.deviceID).Msg("MCP discovery unavailable")
		return true
	}
	for _, request := range requests {
		if err := s.writeMCP(request); err != nil {
			return false
		}
	}
	if s.mcpDirectory.Load() == nil {
		if tools, ready := s.mcp.Tools(); ready {
			s.mcpDirectory.Store(&mcpDirectory{tools: tools})
			log.Info().Int64("device_id", s.deviceID).Int("tools", len(tools)).Msg("MCP directory discovered")
		}
	}
	return true
}

// expireMCPDiscovery is reader-owned and does not impose a socket deadline.
func (s *deviceCaptureSession) expireMCPDiscovery(now time.Time) {
	if s.mcp != nil && s.mcp.Expire(now) {
		log.Debug().Int64("device_id", s.deviceID).Msg("MCP discovery response expired")
	}
	s.mcpCalls.Expire(now)
}

func isMCPMessage(data []byte) bool {
	var envelope struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(data, &envelope) == nil && envelope.Type == "mcp"
}
