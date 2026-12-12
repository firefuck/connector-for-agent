package gateway

import "time"

// Gateway resource limits. Message bounds shared with the connector and the
// bridge live in internal/protocol.
// These are safety bounds, not deployment configuration or secret credentials.
const (
	maxPairBodyBytes     = 4 << 10
	maxMCPRequests       = 256
	pairingLifetime      = 10 * time.Minute
	deviceOnlineWindow   = 10 * time.Second
	defaultLeaseDuration = 5 * time.Minute
	leaseCompletionGrace = time.Minute
	// A persistent session is chosen by the PC operator. It ends on release,
	// local Pause/Stop, a new local generation, policy change or revoke.
	persistentLeaseDuration = 100 * 365 * 24 * time.Hour
	defaultActionTimeout    = 60 * time.Second
	maxActionTimeout        = 300 * time.Second
	maxAuthFailures         = 30
	authFailureWindow       = time.Minute
	maxTrackedClients       = 4096
	maxAuditBytes           = 8 << 20
)
