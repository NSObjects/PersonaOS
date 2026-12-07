package devicehttp

import (
	"encoding/json"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

func (s *deviceCaptureSession) startMCP() bool {
	d, request, err := xiaozhi.StartMCPDiscovery(s.sessionID, time.Now())
	if err != nil {
		return false
	}
	s.mcp = d
	return s.writeMCP(request)
}

func (s *deviceCaptureSession) writeMCP(request xiaozhi.MCPRequest) bool {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.conn.SetWriteDeadline(time.Now().Add(deviceWriteTimeout)); err != nil {
		return false
	}
	return s.conn.WriteJSON(request) == nil
}

// MCP negotiation runs on the socket reader. It cannot block waiting for a
// device response, and it never starts an Agent turn or a motion.
func (s *deviceCaptureSession) handleMCP(data []byte) bool {
	reply, err := xiaozhi.ParseMCPResponse(data, s.sessionID)
	if err != nil {
		return false
	}
	wasReady := s.mcpReady
	requests, err := s.mcp.Advance(reply, time.Now())
	if err != nil {
		log.Debug().Err(err).Int64("device_id", s.deviceID).Msg("MCP discovery unavailable")
		return true
	}
	for _, request := range requests {
		if !s.writeMCP(request) {
			return false
		}
	}
	if !wasReady {
		if tools, ready := s.mcp.Tools(); ready {
			s.mcpReady = true
			log.Info().Int64("device_id", s.deviceID).Int("tools", len(tools)).Msg("MCP directory discovered")
		}
	}
	return true
}

func isMCPMessage(data []byte) bool {
	var envelope struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(data, &envelope) == nil && envelope.Type == "mcp"
}
