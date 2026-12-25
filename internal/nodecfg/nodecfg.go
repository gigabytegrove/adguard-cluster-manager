// Package nodecfg holds settings that belong to this machine only.
package nodecfg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
)

type AGH struct {
	URL        string `json:"url"`
	User       string `json:"user"`
	PassSealed string `json:"passSealed"`
	Binary     string `json:"binary,omitempty"`
	WorkDir    string `json:"workDir,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
	Service    string `json:"service,omitempty"`
	Installed  bool   `json:"installedByUs"`
	Container  bool   `json:"container"`
	DNSAddr    string `json:"dnsAddr"` // address used for local health checks
}

type Resolver struct {
	Managed     bool   `json:"managed"`
	Installed   bool   `json:"installedByUs"`
	Binary      string `json:"binary,omitempty"`
	Addr        string `json:"addr"`
	RootHints   string `json:"rootHints,omitempty"`   // private root for closed networks
	TrustAnchor string `json:"trustAnchor,omitempty"` // DS or DNSKEY file matching RootHints
}

type Config struct {
	NodeID        string            `json:"nodeId"`
	NodeName      string            `json:"nodeName"`
	ClusterID     string            `json:"clusterId,omitempty"`
	MgmtListen    string            `json:"mgmtListen"`
	ClusterListen string            `json:"clusterListen"`
	ClusterAddr   string            `json:"clusterAddr,omitempty"`
	MgmtAddr      string            `json:"mgmtAddr,omitempty"`
	TLSCert       string            `json:"tlsCert,omitempty"` // optional certificate for the web interface
	TLSKey        string            `json:"tlsKey,omitempty"`
	AGH           AGH               `json:"agh"`
	Resolver      Resolver          `json:"resolver"`
	Members       map[string]string `json:"members,omitempty"` // identity cache used until consensus data arrives
	Removed       bool              `json:"removed,omitempty"`
	VIPDisabled   bool              `json:"vipDisabled,omitempty"`

	path string
	mu   sync.Mutex
}

func Load(dir string) (*Config, error) {
	c := &Config{path: filepath.Join(dir, "node.json")}
	b, err := os.ReadFile(c.path)
	if err == nil {
		err = json.Unmarshal(b, c)
	} else if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	if c.NodeID == "" {
		c.NodeID = secret.ID("node")
	}
	if c.NodeName == "" {
		c.NodeName, _ = os.Hostname()
	}
	if c.MgmtListen == "" {
		c.MgmtListen = ":8443"
	}
	if c.ClusterListen == "" {
		c.ClusterListen = ":8444"
	}
	if c.AGH.DNSAddr == "" {
		c.AGH.DNSAddr = "127.0.0.1:53"
	}
	if c.Resolver.Addr == "" {
		c.Resolver.Addr = "127.0.0.1:5335"
	}
	return c, c.Save()
}

func (c *Config) Save() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, _ := json.MarshalIndent(c, "", "  ")
	return secret.WriteFile(c.path, append(b, '\n'), 0o600)
}
