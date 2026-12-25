// Package packaging embeds files shared by packages and archive installations.
package packaging

import _ "embed"

//go:embed adguard-cluster-manager.service
var Unit string
