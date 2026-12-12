package client

import "time"

// MCP bridge bounds. These are safety bounds, not deployment configuration.
const (
	maxBridgeRequests         = 32
	maxBridgeNotifications    = 16
	bridgeNotificationTimeout = 10 * time.Second
)
