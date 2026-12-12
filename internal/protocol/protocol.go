// Package protocol holds the wire types, identifiers and message bounds
// shared by the gateway, the connector and the MCP bridge.
package protocol

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Message bounds shared by the gateway, connector and bridge. These are safety
// bounds, not deployment configuration or secret credentials.
const (
	MaxMessageBytes     = 12 << 20
	MaxControlBodyBytes = 64 << 10
)

// MCPVersion is the MCP protocol revision the gateway and bridge speak.
const MCPVersion = "2025-03-26"

type Command struct {
	DeviceID   string         `json:"device_id,omitempty"`
	LeaseID    string         `json:"lease_id,omitempty"`
	LocalEpoch string         `json:"local_epoch,omitempty"`
	DeviceName string         `json:"device_name,omitempty"`
	AgentID    string         `json:"agent_id,omitempty"`
	AgentName  string         `json:"agent_name,omitempty"`
	ID         string         `json:"id"`
	Action     string         `json:"action"`
	Args       map[string]any `json:"args"`
	Deadline   time.Time      `json:"deadline"`
}
type Result struct {
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

type RPC struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// RequestIDKey normalizes numeric and string IDs without allowing null,
// fractional IDs, or unbounded tracking keys. Types remain distinct.
func RequestIDKey(id json.RawMessage) (string, bool) {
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

// Secret returns 32 random bytes, hex encoded. It panics if the system random
// source fails, because no credential may be issued without it.
func Secret() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
