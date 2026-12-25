// Package brand is the single place that holds product naming and build metadata.
package brand

const (
	Name         = "AdGuard Cluster Manager"
	Slug         = "adguard-cluster-manager"
	Short        = "agcm"
	Developer    = "Gigabyte Grove"
	Author       = "Brad Trammell"
	WindowsDir   = "AdGuardClusterManager"
	MDNSService  = "_agcm._tcp"
	UpdateRepo   = "gigabytegrove/adguard-cluster-manager"
	TokenPrefix  = "AGCM1."
	APIKeyPrefix = "agcm_"
	// HealthZone is answered locally by the managed resolver, so DNS health checks
	// exercise AdGuard Home and Unbound without depending on Internet access.
	HealthZone   = "agcm-health.internal"
	HealthAnswer = "127.0.0.53"

	DefaultMgmtPort     = 8443
	DefaultClusterPort  = 8444
	DefaultResolverPort = 5335
	DefaultAGHPort      = 3000
)

// Set with -ldflags at build time.
var (
	Version   = "0.0.0-dev"
	Commit    = "unknown"
	BuildDate = "unknown"
	// UpdateKey is the base64 Ed25519 public key that signs release checksums.
	// When empty, self-updates are verified by SHA-256 checksum only.
	UpdateKey = ""
)
