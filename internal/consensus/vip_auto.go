package consensus

import "github.com/gigabytegrove/adguard-cluster-manager/internal/model"

// AutoVIPMember appends a vetted member without replacing a concurrent edit.
type AutoVIPMember struct {
	ID          string          `json:"id"`
	Address     string          `json:"address"`
	ClusterAddr string          `json:"clusterAddr"`
	Member      model.VIPMember `json:"member"`
}

// AutoVIPBalance changes placement only if the whole VIP definition is still
// the one seen by the leader. It never removes a failover member.
type AutoVIPBalance struct {
	Expected model.VIP `json:"expected"`
	Preferred string `json:"preferred"`
}
