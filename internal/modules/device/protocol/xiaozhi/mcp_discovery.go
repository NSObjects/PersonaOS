package xiaozhi

import (
	"bytes"
	"errors"
	"time"
)

const (
	mcpDiscoveryTimeout = 5 * time.Second
	maxMCPPages         = 16
	maxMCPTools         = 128
)

// ErrMCPDiscovery identifies an incomplete, invalid or expired tool directory.
var ErrMCPDiscovery = errors.New("xiaozhi MCP discovery failed")

// MCPDiscovery is owned by one connection's reader. It never waits for a
// response or runs a goroutine. No partial directory is published.
type MCPDiscovery struct {
	session  string
	deadline time.Time
	pending  uint32
	lastID   uint32
	pages    int
	tools    map[string]MCPTool
	cursors  map[string]bool
	ready    bool
}

// StartMCPDiscovery builds the initial native MCP request and its state.
func StartMCPDiscovery(session string, now time.Time) (*MCPDiscovery, MCPRequest, error) {
	request, err := MCPInitialize(session, 1)
	if err != nil {
		return nil, MCPRequest{}, err
	}
	d := &MCPDiscovery{
		session: session, deadline: now.Add(mcpDiscoveryTimeout), pending: 1, lastID: 1,
		tools: make(map[string]MCPTool), cursors: make(map[string]bool),
	}
	return d, request, nil
}

// Advance handles only the outstanding request ID. Duplicate and unrelated
// responses cannot alter discovery. On failure discard the entire directory.
func (d *MCPDiscovery) Advance(reply MCPResponse, now time.Time) ([]MCPRequest, error) {
	if d.pending == 0 {
		return nil, nil
	}
	if d.Expire(now) {
		return nil, ErrMCPDiscovery
	}
	if reply.ID != d.pending {
		return nil, nil
	}
	// Each correlated response gets its own budget for the next request.
	// Unrelated and duplicate responses never extend the deadline.
	d.deadline = now.Add(mcpDiscoveryTimeout)
	if d.pending == 1 {
		return d.initialized(reply)
	}
	return d.page(reply)
}

func (d *MCPDiscovery) initialized(reply MCPResponse) ([]MCPRequest, error) {
	if err := reply.CheckInitialize(); err != nil {
		return nil, d.fail()
	}
	notice, err := MCPInitialized(d.session)
	if err != nil {
		return nil, d.fail()
	}
	request, err := d.list("")
	if err != nil {
		return nil, err
	}
	return []MCPRequest{notice, request}, nil
}

func (d *MCPDiscovery) list(cursor string) (MCPRequest, error) {
	if d.pages >= maxMCPPages || d.cursors[cursor] {
		return MCPRequest{}, d.fail()
	}
	d.cursors[cursor] = true
	d.pages++
	d.lastID++
	d.pending = d.lastID
	request, err := MCPListTools(d.session, d.pending, cursor)
	if err != nil {
		return MCPRequest{}, d.fail()
	}
	return request, nil
}

func (d *MCPDiscovery) page(reply MCPResponse) ([]MCPRequest, error) {
	page, err := reply.ToolPage()
	if err != nil || len(d.tools)+len(page.Tools) > maxMCPTools {
		return nil, d.fail()
	}
	for _, entry := range page.Tools {
		if _, exists := d.tools[entry.Name]; exists {
			return nil, d.fail()
		}
		d.tools[entry.Name] = entry
	}
	if page.NextCursor == "" {
		d.pending = 0
		d.ready = true
		return nil, nil
	}
	request, err := d.list(page.NextCursor)
	if err != nil {
		return nil, err
	}
	return []MCPRequest{request}, nil
}

// Expire abandons an unanswered request without affecting the voice socket.
// The reader may call it at ordinary message boundaries; no worker is needed.
func (d *MCPDiscovery) Expire(now time.Time) bool {
	if d.pending == 0 || now.Before(d.deadline) {
		return false
	}
	d.discard()
	return true
}

func (d *MCPDiscovery) fail() error {
	d.discard()
	return ErrMCPDiscovery
}

func (d *MCPDiscovery) discard() {
	d.pending = 0
	d.tools = nil
	d.ready = false
}

// Tools returns a detached complete snapshot, never a partial directory.
// The caller still needs server-owned bindings and published authorization.
func (d *MCPDiscovery) Tools() (map[string]MCPTool, bool) {
	if !d.ready {
		return nil, false
	}
	tools := make(map[string]MCPTool, len(d.tools))
	for name, entry := range d.tools {
		entry.InputSchema = bytes.Clone(entry.InputSchema)
		tools[name] = entry
	}
	return tools, true
}
