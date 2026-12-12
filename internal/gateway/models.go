package gateway

import (
	"relaydesk/internal/protocol"
	"time"
)

type Device struct {
	LocalEpoch   string    `json:"local_epoch,omitempty"`
	Paused       bool      `json:"paused"`
	Persistent   bool      `json:"persistent_session,omitempty"`
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Key          string    `json:"key,omitempty"`
	Revoked      bool      `json:"revoked"`
	LastSeen     time.Time `json:"last_seen"`
	Platform     string    `json:"platform"`
	Capabilities []string  `json:"capabilities"`
}
type Agent struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Key     string   `json:"key,omitempty"`
	Devices []string `json:"devices"`
	Tools   []string `json:"tools"` // nil is the legacy unrestricted policy; [] denies all.
	Revoked bool     `json:"revoked"`
}
type Pair struct {
	Name    string
	Expires time.Time
}
type State struct {
	Devices map[string]*Device
	Agents  map[string]*Agent
	Pairs   map[string]Pair
}
type job struct {
	protocol.Command
	owner     string
	device    string
	done      chan protocol.Result
	delivered bool
}
type lease struct {
	ID    string    `json:"id,omitempty"`
	Owner string    `json:"owner"`
	Until time.Time `json:"until"`
}
