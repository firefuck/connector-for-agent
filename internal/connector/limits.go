package connector

import "time"

// helperSendTimeout bounds how long SendWait waits for room in the local
// window helper's queue.
const helperSendTimeout = 2 * time.Second
