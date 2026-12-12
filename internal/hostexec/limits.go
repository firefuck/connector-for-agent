package hostexec

// Resource bounds for host actions. These are safety bounds, not deployment
// configuration.
const (
	maxFileBytes        = 4 << 20
	maxShellOutputBytes = 1 << 20
	maxScreenshotBytes  = 8 << 20
	maxDirectoryEntries = 2000
)
