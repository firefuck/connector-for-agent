package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"relaydesk"
	"strings"
	"sync"
)

func Tools() []map[string]any {
	defs := []struct {
		name, desc string
		props      map[string]any
		required   []string
	}{
		{"devices_list", "List authorized devices. Last seen older than 10 seconds means offline.", nil, nil},
		{"session_acquire", "Acquire exclusive device lease before control: five minutes renewed by each action, or held until release or local Pause/Stop when the PC operator enabled a persistent session.", nil, []string{"device_id"}},
		{"session_release", "Release lease and cancel pending work.", nil, []string{"device_id"}},
		{"system_info", "OS, user, session and backend capabilities.", nil, []string{"device_id"}},
		{"desktop_screenshot", "Capture PNG: Windows/X11 desktop or the consented GNOME Wayland monitor. Includes frame metadata when available.", nil, []string{"device_id"}},
		{"desktop_click", "Click at absolute desktop coordinates. button: left, right, middle; count: 1 or 2.", map[string]any{"x": num(), "y": num(), "button": str(), "count": num()}, []string{"device_id", "x", "y"}},
		{"desktop_move", "Move mouse to absolute coordinates.", map[string]any{"x": num(), "y": num()}, []string{"device_id", "x", "y"}},
		{"desktop_scroll", "Scroll signed wheel steps, positive is up.", map[string]any{"steps": num()}, []string{"device_id", "steps"}},
		{"desktop_type", "Type literal Unicode text (Linux uses clipboard paste).", map[string]any{"text": str()}, []string{"device_id", "text"}},
		{"desktop_key", "Press chord, e.g. ctrl+l, ctrl+shift+p, enter, alt+tab, win+r.", map[string]any{"key": str()}, []string{"device_id", "key"}},
		{"browser_open", "Open an http/https URL in default browser.", map[string]any{"url": str()}, []string{"device_id", "url"}},
		{"system_exec", "Execute shell command as connector user; capped output. Non-interactive, no PTY.", map[string]any{"command": str(), "cwd": str(), "timeout_seconds": num()}, []string{"device_id", "command"}},
		{"system_exec_root", "Execute shell command as root via passwordless sudo (sudo -n). Works only when the local operator enabled root access on that PC; check system_info capabilities for system_exec_root. Non-interactive, no PTY.", map[string]any{"command": str(), "cwd": str(), "timeout_seconds": num()}, []string{"device_id", "command"}},
		{"files_read", "Read file, max 4 MiB, returns base64.", map[string]any{"path": str()}, []string{"device_id", "path"}},
		{"files_write", "Write base64 file content, max 4 MiB. Overwrites only when overwrite=true.", map[string]any{"path": str(), "base64": str(), "overwrite": map[string]any{"type": "boolean"}}, []string{"device_id", "path", "base64"}},
		{"files_list", "List directory entries, maximum 2000.", map[string]any{"path": str()}, []string{"device_id", "path"}},
	}
	out := []map[string]any{}
	for _, d := range defs {
		p := map[string]any{}
		if d.name != "devices_list" {
			p["device_id"] = str()
		}
		for k, v := range d.props {
			p[k] = v
		}
		if strings.HasPrefix(d.name, "desktop_") && d.name != "desktop_screenshot" {
			p["frame_id"] = str()
		}
		req := d.required
		if req == nil {
			req = []string{}
		}
		out = append(out, map[string]any{"name": d.name, "description": d.desc, "inputSchema": map[string]any{"type": "object", "properties": p, "required": req, "additionalProperties": false}})
	}
	return out
}
func str() map[string]any { return map[string]any{"type": "string"} }
func num() map[string]any { return map[string]any{"type": "integer"} }

type RPC struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

const MCPVersion = "2025-03-26"

// requestIDKey normalizes numeric and string IDs without allowing null,
// fractional IDs, or unbounded tracking keys. Types remain distinct.
func requestIDKey(id json.RawMessage) (string, bool) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(id))
	dec.UseNumber()
	if dec.Decode(&value) != nil {
		return "", false
	}
	switch v := value.(type) {
	case string:
		if len(v) <= 256 {
			return "s:" + v, true
		}
	case json.Number:
		if _, err := v.Int64(); err == nil {
			return "n:" + v.String(), true
		}
	}
	return "", false
}

func rpcError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	reply(w, status, map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}

func (g *Gateway) mcp(w http.ResponseWriter, r *http.Request) {
	key := bearer(r)
	g.mu.Lock()
	agent := g.agent(key)
	owner := ""
	if agent != nil {
		owner = agent.ID
	}
	g.mu.Unlock()
	if owner == "" {
		g.authFailed(r)
		fail(w, 401, "unauthorized agent")
		return
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		fail(w, 405, "SSE stream not offered")
		return
	}
	if version := r.Header.Get("MCP-Protocol-Version"); version != "" && version != MCPVersion {
		fail(w, 400, "unsupported MCP protocol version")
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		fail(w, 415, "application/json required")
		return
	}
	var req RPC
	r.Body = http.MaxBytesReader(w, r.Body, maxMessageBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		code := -32700
		if _, ok := err.(*json.UnmarshalTypeError); ok {
			code = -32600
		}
		rpcError(w, 400, nil, code, "invalid JSON-RPC request")
		return
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		rpcError(w, 400, nil, -32700, "expected one JSON-RPC message")
		return
	}
	idKey, validID := requestIDKey(req.ID)
	if req.JSONRPC != "2.0" || req.Method == "" || (len(req.ID) != 0 && !validID) {
		rpcError(w, 400, nil, -32600, "invalid request")
		return
	}
	if len(req.ID) == 0 {
		if req.Method == "notifications/cancelled" {
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(req.Params, &p) == nil {
				if target, ok := requestIDKey(p.RequestID); ok {
					g.mu.Lock()
					if cancel := g.mcpRequests[owner+"/"+target]; cancel != nil {
						cancel()
					}
					g.mu.Unlock()
				}
			}
		}
		reply(w, 202, nil)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	trackedID := owner + "/" + idKey
	g.mu.Lock()
	if g.mcpRequests == nil {
		g.mcpRequests = map[string]context.CancelFunc{}
	}
	if g.closed || len(g.mcpRequests) >= maxMCPRequests || g.mcpRequests[trackedID] != nil {
		g.mu.Unlock()
		rpcError(w, 200, req.ID, -32000, "gateway busy, shutting down or duplicate request ID")
		return
	}
	g.mcpRequests[trackedID] = cancel
	g.mu.Unlock()
	// Free the shared slot before writing: a client that stops reading its
	// responses must not exhaust maxMCPRequests for every other agent.
	var untrack sync.Once
	release := func() { untrack.Do(func() { g.mu.Lock(); delete(g.mcpRequests, trackedID); g.mu.Unlock() }) }
	defer release()
	var result any
	switch req.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": MCPVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": relaydesk.ID, "version": relaydesk.Version}, "instructions": "Use devices_list, then session_acquire. Release after task. Inspect screenshots; do not assume GUI actions succeeded. Use a fresh screenshot before EACH GUI input and verify with another screenshot afterward. GNOME Wayland requires local portal consent; Windows requires an unlocked interactive session. Local Pause/Stop cancels jobs and requires a fresh lease after local Resume. Tool permissions may change; denied cached tools remain denied. Cancellation stops pending work, but cannot undo completed effects."}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": g.ToolsForAgent(key)}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if json.Unmarshal(req.Params, &p) != nil || p.Name == "" {
			release()
			rpcError(w, 200, req.ID, -32602, "invalid params")
			return
		}
		if err := validateTool(p.Name, p.Arguments); err != nil {
			release()
			rpcError(w, 200, req.ID, -32602, err.Error())
			return
		}
		data, err := g.CallContext(ctx, key, p.Name, p.Arguments)
		if err != nil {
			result = map[string]any{"isError": true, "content": []any{map[string]string{"type": "text", "text": err.Error()}}}
		} else if m, ok := data.(map[string]any); ok && m["mimeType"] == "image/png" {
			metadata := map[string]any{}
			for k, v := range m {
				if k != "base64" && k != "mimeType" {
					metadata[k] = v
				}
			}
			metadata["coordinate_hint"] = "Add origin_x/origin_y to screenshot-relative pixels. A selected Wayland monitor has origin (0,0). Take a new screenshot before each input."
			encoded, _ := json.Marshal(metadata)
			result = map[string]any{"content": []any{map[string]any{"type": "image", "mimeType": "image/png", "data": m["base64"]}, map[string]any{"type": "text", "text": string(encoded)}}}
		} else {
			b, _ := json.Marshal(data)
			result = map[string]any{"content": []any{map[string]string{"type": "text", "text": string(b)}}}
		}
	default:
		release()
		rpcError(w, 200, req.ID, -32601, "unknown method")
		return
	}
	release()
	reply(w, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

func validateTool(name string, args map[string]any) error {
	for _, t := range Tools() {
		if t["name"] != name {
			continue
		}
		schema := t["inputSchema"].(map[string]any)
		props := schema["properties"].(map[string]any)
		for _, k := range schema["required"].([]string) {
			if _, ok := args[k]; !ok {
				return fmt.Errorf("missing argument: %s", k)
			}
		}
		for k, v := range args {
			p, ok := props[k]
			if !ok {
				return fmt.Errorf("unknown argument: %s", k)
			}
			typ := p.(map[string]any)["type"]
			valid := false
			switch typ {
			case "string":
				_, valid = v.(string)
			case "boolean":
				_, valid = v.(bool)
			case "integer":
				n, ok := v.(float64)
				valid = ok && n >= -2147483648 && n <= 2147483647 && float64(int64(n)) == n
			}
			if !valid {
				return fmt.Errorf("invalid argument type: %s", k)
			}
		}
		return nil
	}
	return fmt.Errorf("unknown tool: %s", name)
}
