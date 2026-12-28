// Package model defines the replicated cluster state.
package model

import (
	"encoding/json"
	"time"
)

const (
	RoleVoter    = "voter"
	RoleNonVoter = "nonvoter"

	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"

	PolicyImport  = "import"
	PolicyReview  = "review"
	PolicyRestore = "restore"
)

type Cluster struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"createdAt"`
	Generation int       `json:"generation"` // increased by disaster recovery
	CACert     string    `json:"caCert"`
	CAKey      string    `json:"caKeySealed"`
}

type Node struct {
	PolicyID       string    `json:"policyId,omitempty"`
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	ClusterAddr    string    `json:"clusterAddr"`
	MgmtAddr       string    `json:"mgmtAddr"`
	CertFP         string    `json:"certFp"`
	PrevCertFP     string    `json:"prevCertFp,omitempty"`
	CertExpires    time.Time `json:"certExpires"`
	Role           string    `json:"role"`
	RolePinned     bool      `json:"rolePinned"` // set manually, so automatic voter balancing leaves it alone
	JoinedAt       time.Time `json:"joinedAt"`
	OS             string    `json:"os"`
	Arch           string    `json:"arch"`
	Version        string    `json:"version"`
	VIPCapable     bool      `json:"vipCapable"`
	VIPReason      string    `json:"vipReason,omitempty"`
	Maintenance    bool      `json:"maintenance"`
	LocalSections  []string  `json:"localSections"` // sections this node is allowed to manage itself
	MaintenanceWhy string    `json:"maintenanceWhy,omitempty"`
}

type Section struct {
	Value     json.RawMessage `json:"value"`
	Revision  uint64          `json:"revision"`
	UpdatedAt time.Time       `json:"updatedAt"`
	By        string          `json:"by"`
	Origin    string          `json:"origin"`
}

type Revision struct {
	Revision uint64                     `json:"revision"`
	At       time.Time                  `json:"at"`
	Proposed time.Time                  `json:"proposedAt"`
	By       string                     `json:"by"`
	Origin   string                     `json:"origin"`
	Message  string                     `json:"message"`
	Source   string                     `json:"source"` // ui, api, import, rollback, setup, restore
	Changed  []string                   `json:"changed"`
	Before   map[string]json.RawMessage `json:"before,omitempty"`
	After    map[string]json.RawMessage `json:"after,omitempty"`
}

type Pending struct {
	PolicyID     string          `json:"policyId,omitempty"`
	ID           string          `json:"id"`
	Node         string          `json:"node"`
	Section      string          `json:"section"`
	Kind         string          `json:"kind"` // drift or conflict
	DetectedAt   time.Time       `json:"detectedAt"`
	LocalValue   json.RawMessage `json:"localValue"`
	LocalHash    string          `json:"localHash"`
	ClusterValue json.RawMessage `json:"clusterValue"`
	ClusterRev   uint64          `json:"clusterRevision"`
	Status       string          `json:"status"` // open, accepted, rejected
	ResolvedBy   string          `json:"resolvedBy,omitempty"`
	ResolvedAt   *time.Time      `json:"resolvedAt,omitempty"`
}

type ApplyStatus struct {
	PolicyID string    `json:"policyId,omitempty"`
	Node     string    `json:"node"`
	Revision uint64    `json:"revision"`
	Status   string    `json:"status"` // applied, partial, failed, held
	Error    string    `json:"error,omitempty"`
	TxID     string    `json:"txId"`
	At       time.Time `json:"at"`
	Attempt  int       `json:"attempt"`
}

type User struct {
	Name         string    `json:"name"`
	Role         string    `json:"role"`
	PasswordHash string    `json:"passwordHash"`
	Epoch        int       `json:"epoch"` // raising it ends every session
	MFASealed    string    `json:"mfaSealed,omitempty"`
	MFARecovery  []string  `json:"mfaRecoveryHashes,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	Disabled     bool      `json:"disabled"`
}

type APIToken struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Hash      string     `json:"tokenHash"`
	Role      string     `json:"role"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

type EnrollToken struct {
	NewPolicyName string    `json:"newPolicyName,omitempty"`
	PolicyID      string    `json:"policyId,omitempty"`
	ID            string    `json:"id"`
	Hash          string    `json:"tokenHash"`
	Role          string    `json:"role"` // empty means automatic
	CreatedBy     string    `json:"createdBy"`
	CreatedAt     time.Time `json:"createdAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
	UsedBy        string    `json:"usedBy,omitempty"`
}

type VIPMember struct {
	Node          string `json:"node"`
	Interface     string `json:"interface"`
	Priority      int    `json:"priority"`
	ActivateAfter int64  `json:"activateAfter,omitempty"` // Unix milliseconds; existing members learn the new peer first
}

type VIP struct {
	PolicyID        string      `json:"policyId,omitempty"`
	NetworkID       string      `json:"networkId,omitempty"`
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	Address         string      `json:"address"` // CIDR notation
	VRID            int         `json:"vrid"`
	Members         []VIPMember `json:"members"`
	Preempt         bool        `json:"preempt"`
	PreemptDelay    int         `json:"preemptDelay"`
	Unicast         bool        `json:"unicast"`
	AdvertMs        int         `json:"advertMs"`
	CheckSeconds    int         `json:"checkSeconds"`
	Rise            int         `json:"rise"`
	Fall            int         `json:"fall"`
	Enabled         bool        `json:"enabled"`
	AutoMembers     bool        `json:"autoMembers,omitempty"`
	ManualPlacement bool        `json:"manualPlacement,omitempty"` // keep an explicitly selected preferred node
}

type Channel struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Type         string   `json:"type"` // webhook, email, monita, ntfy
	Enabled      bool     `json:"enabled"`
	URL          string   `json:"url,omitempty"`
	SMTPHost     string   `json:"smtpHost,omitempty"`
	SMTPPort     int      `json:"smtpPort,omitempty"`
	SMTPUser     string   `json:"smtpUser,omitempty"`
	SMTPTLS      string   `json:"smtpTls,omitempty"` // starttls, tls, none
	From         string   `json:"from,omitempty"`
	To           []string `json:"to,omitempty"`
	SecretSealed string   `json:"secretSealed,omitempty"`
	Events       []string `json:"events"` // empty means every event
}

type Settings struct {
	DriftPolicy           string    `json:"driftPolicy"`
	ReconcileSeconds      int       `json:"reconcileSeconds"`
	QueryCollection       bool      `json:"queryCollection"`
	QueryPollSeconds      int       `json:"queryPollSeconds"`
	QueryRetentionDays    int       `json:"queryRetentionDays"`
	QueryMaxRows          int       `json:"queryMaxRows"`
	MetricSeconds         int       `json:"metricSeconds"`
	MetricRetentionDays   int       `json:"metricRetentionDays"`
	EventRetentionDays    int       `json:"eventRetentionDays"`
	SyncRetentionDays     int       `json:"syncRetentionDays"`
	SessionHours          int       `json:"sessionHours"`
	AutoVoters            bool      `json:"autoVoters"`
	NotifyCooldownMin     int       `json:"notifyCooldownMinutes"`
	Channels              []Channel `json:"channels"`
	TunnelDetection       bool      `json:"tunnelDetection"`
	TunnelUniqueLabels    int       `json:"tunnelUniqueLabels"`
	TunnelLabelLength     int       `json:"tunnelLabelLength"`
	BypassDetection       bool      `json:"bypassDetection"`
	BackupHour            int       `json:"backupHour"`
	BackupKeep            int       `json:"backupKeep"`
	BackupEnabled         bool      `json:"backupEnabled"`
	UpdateCheck           bool      `json:"updateCheck"`
	UpdateSchedule        bool      `json:"updateSchedule"`
	OSUpdateSchedule      bool      `json:"osUpdateSchedule"`
	OSRebootSchedule      bool      `json:"osRebootSchedule"`
	ManagerFollowDisabled bool      `json:"managerFollowDisabled"`
	UpdateWeekday         int       `json:"updateWeekday"`
	UpdateHour            int       `json:"updateHour"`
	DiscoveryAdvertise    bool      `json:"discoveryAdvertise"`
	HistoryRevisions      int       `json:"historyRevisions"`
}

func DefaultSettings() Settings {
	return Settings{DriftPolicy: PolicyReview, ReconcileSeconds: 30, QueryCollection: true, QueryPollSeconds: 5, QueryRetentionDays: 7,
		QueryMaxRows: 500000, MetricSeconds: 60, MetricRetentionDays: 14, EventRetentionDays: 90, SyncRetentionDays: 30, SessionHours: 24 * 14,
		AutoVoters: true, NotifyCooldownMin: 30, TunnelDetection: true, TunnelUniqueLabels: 60, TunnelLabelLength: 28, BypassDetection: true,
		BackupHour: 3, BackupKeep: 14, BackupEnabled: true, UpdateCheck: true, UpdateWeekday: 0, UpdateHour: 4, DiscoveryAdvertise: true, HistoryRevisions: 100}
}

type UpdateStep struct {
	Node      string            `json:"node"`
	Component string            `json:"component"`
	From      string            `json:"from"`
	To        string            `json:"to"`
	Status    string            `json:"status"` // waiting, running, done, failed, rolledback, skipped
	Phase     string            `json:"phase"`
	Log       []string          `json:"log"`
	StartedAt *time.Time        `json:"startedAt,omitempty"`
	EndedAt   *time.Time        `json:"endedAt,omitempty"`
	Meta      map[string]string `json:"meta,omitempty"`
}

type UpdatePlan struct {
	ID        string       `json:"id"`
	CreatedAt time.Time    `json:"createdAt"`
	CreatedBy string       `json:"createdBy"`
	Status    string       `json:"status"` // running, done, failed, cancelled
	Error     string       `json:"error,omitempty"`
	Steps     []UpdateStep `json:"steps"`
}

type State struct {
	SetupCompleted    map[string]bool               `json:"setupCompleted,omitempty"`
	PolicyMode        bool                          `json:"policyMode,omitempty"`
	Policies          map[string]*DNSPolicy         `json:"policies,omitempty"`
	DefaultPolicyName string                        `json:"defaultPolicyName,omitempty"`
	Networks          map[string]ServiceNetwork     `json:"networks,omitempty"`
	Index             uint64                        `json:"index"` // log entry that produced this state
	Cluster           Cluster                       `json:"cluster"`
	Nodes             map[string]*Node              `json:"nodes"`
	Revoked           map[string]time.Time          `json:"revoked"` // certificate fingerprint
	Users             map[string]*User              `json:"users"`
	APITokens         map[string]*APIToken          `json:"apiTokens"`
	EnrollTokens      map[string]*EnrollToken       `json:"enrollTokens"`
	Revision          uint64                        `json:"revision"`
	Sections          map[string]Section            `json:"sections"`
	History           []Revision                    `json:"history"`
	Overrides         map[string]map[string]Section `json:"overrides"`
	Pending           map[string]*Pending           `json:"pending"`
	Status            map[string]*ApplyStatus       `json:"status"`
	VIPs              map[string]*VIP               `json:"vips"`
	Settings          Settings                      `json:"settings"`
	Plan              *UpdatePlan                   `json:"plan,omitempty"`
	RevokedSessions   map[string]time.Time          `json:"revokedSessions"`
}

func NewState() *State {
	return &State{Nodes: map[string]*Node{}, Revoked: map[string]time.Time{}, Users: map[string]*User{}, APITokens: map[string]*APIToken{},
		EnrollTokens: map[string]*EnrollToken{}, Sections: map[string]Section{}, Overrides: map[string]map[string]Section{},
		Pending: map[string]*Pending{}, Status: map[string]*ApplyStatus{}, VIPs: map[string]*VIP{}, Settings: DefaultSettings(),
		RevokedSessions: map[string]time.Time{}}
}

// Desired returns the value a node should hold and whether it is an override.
func (s *State) Desired(node, section string) (json.RawMessage, bool, bool) {
	p := s.NodePolicy(node)
	if p == nil {
		return nil, false, false
	}
	if p.ID == DefaultPolicyID {
		if o, ok := s.Overrides[node][section]; ok {
			return o.Value, true, true
		}
	}
	v, ok := p.Sections[section]
	return v.Value, false, ok
}

func (s *State) Voters() int {
	n := 0
	for _, x := range s.Nodes {
		if x.Role == RoleVoter {
			n++
		}
	}
	return n
}
