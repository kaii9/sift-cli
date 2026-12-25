package version

const (
	// ProtocolVersion is the versioned JSON output envelope schemaVersion.
	ProtocolVersion = 1

	// MinEngineVersion is the minimum Sift Engine version with local HTTP RPC/SSE support.
	MinEngineVersion = "2.7.0"

	// RecommendedEngineVersion is the current Sift Engine release verified against this CLI.
	RecommendedEngineVersion = "2.8.2"
)

var (
	// ClientVersion may be overridden via -ldflags at build time.
	ClientVersion = "0.4.0"
	Commit        = "dev"
	BuildDate     = "unknown"
)
