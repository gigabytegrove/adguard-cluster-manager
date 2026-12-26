package consensus

import "github.com/gigabytegrove/adguard-cluster-manager/internal/model"

// AutoVIPMember appends a vetted member without replacing a concurrent edit.
type AutoVIPMember struct {
	ID          string          `json:"id"`
	Address     string          `json:"address"`
	ClusterAddr string          `json:"clusterAddr"`
	Member      model.VIPMember `json:"member"`
}
