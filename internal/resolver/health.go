package resolver

import (
	"context"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
)

// Healthy performs a real lookup answered by Unbound itself.
func (m *Manager) Healthy(ctx context.Context) error {
	return dnsprobe.Health(ctx, m.Cfg.Resolver.Addr, "")
}
