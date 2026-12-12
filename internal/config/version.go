package config

// Build metadata injected at compile time via -ldflags during Docker / CI releases.
var (
	Version   = "dev"
	Commit    = "none"
	BuildDate = "unknown"
)
