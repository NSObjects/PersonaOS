package xiaozhi

import (
	"errors"
	"testing"
	"time"
)

func startTestDiscovery(t *testing.T, now time.Time) *MCPDiscovery {
	t.Helper()
	d, req, err := StartMCPDiscovery(mcpTestSession, now)
	if err != nil || req.Payload.ID != 1 || req.Payload.Method != "initialize" {
		t.Fatalf("start request=%+v err=%v", req, err)
	}
	return d
}

func initTestDiscovery(t *testing.T, d *MCPDiscovery, now time.Time) {
	t.Helper()
	reply := parseMCPFixture(t, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}}}}`)
	next, err := d.Advance(reply, now)
	if err != nil || len(next) != 2 || next[0].Payload.ID != 0 || next[1].Payload.ID != 2 {
		t.Fatalf("initialization requests=%v err=%v", next, err)
	}
}

func TestMCPDiscoveryCompleteDirectory(t *testing.T) {
	now := time.Now()
	d := startTestDiscovery(t, now)
	initTestDiscovery(t, d, now)
	first := parseMCPFixture(t, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"self.otto.action","inputSchema":{"type":"object"}}],"nextCursor":"next"}}`)
	next, err := d.Advance(first, now)
	if err != nil || len(next) != 1 || next[0].Payload.ID != 3 {
		t.Fatalf("pagination=%v err=%v", next, err)
	}
	if _, ready := d.Tools(); ready {
		t.Fatal("partial directory published")
	}
	next, err = d.Advance(first, now)
	if err != nil || len(next) != 0 {
		t.Fatalf("duplicate response advanced discovery: %v %v", next, err)
	}
	last := parseMCPFixture(t, `{"jsonrpc":"2.0","id":3,"result":{"tools":[{"name":"self.otto.stop","inputSchema":{"type":"object"}}]}}`)
	next, err = d.Advance(last, now)
	tools, ready := d.Tools()
	if err != nil || len(next) != 0 || !ready || len(tools) != 2 {
		t.Fatalf("directory=%v ready=%t err=%v", tools, ready, err)
	}
	tools[mcpTestActionTool].InputSchema[0] = '['
	delete(tools, mcpTestActionTool)
	again, _ := d.Tools()
	if len(again) != 2 || again[mcpTestActionTool].InputSchema[0] != '{' {
		t.Fatal("snapshot mutation changed discovery")
	}
}

func TestMCPDiscoveryRejectsPartialDirectory(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		late    bool
	}{
		{name: "repeat_cursor", payload: `{"jsonrpc":"2.0","id":3,"result":{"tools":[],"nextCursor":"next"}}`},
		{name: "duplicate_tool", payload: `{"jsonrpc":"2.0","id":3,"result":{"tools":[{"name":"one","inputSchema":{}}]}}`},
		{name: "expired", payload: `{"jsonrpc":"2.0","id":3,"result":{"tools":[]}}`, late: true},
		{name: "remote_error", payload: `{"jsonrpc":"2.0","id":3,"error":{"code":-1,"message":"failure"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			d := startTestDiscovery(t, now)
			initTestDiscovery(t, d, now)
			first := parseMCPFixture(t, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"one","inputSchema":{}}],"nextCursor":"next"}}`)
			if _, err := d.Advance(first, now); err != nil {
				t.Fatal(err)
			}
			if tc.late {
				now = now.Add(mcpDiscoveryTimeout)
			}
			reply := parseMCPFixture(t, tc.payload)
			if _, err := d.Advance(reply, now); !errors.Is(err, ErrMCPDiscovery) {
				t.Fatalf("discovery error=%v", err)
			}
			if tools, ready := d.Tools(); ready || len(tools) != 0 {
				t.Fatal("failed discovery exposed tools")
			}
			if next, err := d.Advance(reply, now); err != nil || len(next) != 0 {
				t.Fatalf("failed discovery restarted: %v %v", next, err)
			}
		})
	}
}

func TestMCPDiscoveryUsesPerRequestDeadline(t *testing.T) {
	now := time.Now()
	d := startTestDiscovery(t, now)
	step := mcpDiscoveryTimeout - time.Millisecond
	initTestDiscovery(t, d, now.Add(step))
	first := parseMCPFixture(t, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"one","inputSchema":{}}],"nextCursor":"next"}}`)
	if requests, err := d.Advance(first, now.Add(2*step)); err != nil || len(requests) != 1 {
		t.Fatalf("first page: requests=%v err=%v", requests, err)
	}
	last := parseMCPFixture(t, `{"jsonrpc":"2.0","id":3,"result":{"tools":[]}}`)
	if _, err := d.Advance(last, now.Add(3*step)); err != nil {
		t.Fatal(err)
	}
	if tools, ready := d.Tools(); !ready || len(tools) != 1 {
		t.Fatalf("directory: tools=%v ready=%t", tools, ready)
	}
}

func TestMCPDiscoveryUnrelatedResponseDoesNotExtendDeadline(t *testing.T) {
	now := time.Now()
	d := startTestDiscovery(t, now)
	unrelated := parseMCPFixture(t, `{"jsonrpc":"2.0","id":99,"result":{}}`)
	if _, err := d.Advance(unrelated, now.Add(mcpDiscoveryTimeout-time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if !d.Expire(now.Add(mcpDiscoveryTimeout)) || d.Expire(now.Add(2*mcpDiscoveryTimeout)) {
		t.Fatal("expiration must occur once at the original deadline")
	}
	if _, ready := d.Tools(); ready {
		t.Fatal("expired discovery exposed tools")
	}
}
