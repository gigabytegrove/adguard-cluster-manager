package model

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const DefaultPolicyID = "default"
const PolicyVersion = "1.1.0"

// The default policy retains the legacy state fields so old snapshots and
// rolling upgrades of single-policy clusters remain readable.
type DNSPolicy struct {
	ID       string             `json:"id"`
	Name     string             `json:"name"`
	Revision uint64             `json:"revision"`
	Sections map[string]Section `json:"sections"`
	History  []Revision         `json:"history"`
}

func PolicyID(id string) string {
	if id == "" {
		return DefaultPolicyID
	}
	return id
}

func (s *State) Policy(id string) *DNSPolicy {
	id = PolicyID(id)
	if id == DefaultPolicyID {
		name := s.DefaultPolicyName
		if name == "" {
			name = "Default"
		}
		return &DNSPolicy{ID: id, Name: name, Revision: s.Revision, Sections: s.Sections, History: s.History}
	}
	return s.Policies[id]
}

func (s *State) NodePolicy(node string) *DNSPolicy {
	if n := s.Nodes[node]; n != nil {
		return s.Policy(n.PolicyID)
	}
	return nil
}

func (s *State) PolicyNodes(id string) []string {
	out := []string{}
	for key, n := range s.Nodes {
		if PolicyID(n.PolicyID) == PolicyID(id) {
			out = append(out, key)
		}
	}
	return out
}

func SupportsPolicies(version string) bool {
	version = strings.TrimPrefix(version, "v")
	core, _, _ := strings.Cut(version, "+")
	core, pre, _ := strings.Cut(core, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	nums := [3]int{}
	for i, p := range parts {
		n, e := strconv.Atoi(p)
		if e != nil || n < 0 {
			return false
		}
		nums[i] = n
	}
	return nums[0] > 1 || nums[0] == 1 && (nums[1] > 1 || nums[1] == 1 && (nums[2] > 0 || pre == ""))
}

func (s *State) PoliciesReady() bool {
	if len(s.Nodes) == 0 {
		return false
	}
	for _, n := range s.Nodes {
		if !SupportsPolicies(n.Version) {
			return false
		}
	}
	return true
}

func (s *State) CheckPolicyVIP(v VIP) error {
	if s.Policy(v.PolicyID) == nil {
		return fmt.Errorf("unknown DNS policy")
	}
	for _, m := range v.Members {
		if n := s.Nodes[m.Node]; n == nil || PolicyID(n.PolicyID) != PolicyID(v.PolicyID) {
			return fmt.Errorf("VIP member %s does not belong to its DNS policy", m.Node)
		}
	}
	return nil
}

func (p *DNSPolicy) Values() map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for k, v := range p.Sections {
		out[k] = v.Value
	}
	return out
}

// SupportsSetupCompletion reports whether a member understands the
// replicated setup completion operation.
func SupportsSetupCompletion(version string) bool {
	version = strings.TrimPrefix(version, "v")
	core, _, _ := strings.Cut(version, "+")
	core, pre, _ := strings.Cut(core, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	nums := [3]int{}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return false
		}
		nums[i] = n
	}
	return nums[0] > 1 ||
		nums[0] == 1 && (nums[1] > 1 ||
			nums[1] == 1 && (nums[2] > 7 ||
				nums[2] == 7 && pre == ""))
}

// SetupCompletionReady prevents new consensus operations from being
// committed while any registered member runs an incompatible version.
func (s *State) SetupCompletionReady() bool {
	if len(s.Nodes) == 0 {
		return false
	}
	for _, n := range s.Nodes {
		if !SupportsSetupCompletion(n.Version) {
			return false
		}
	}
	return true
}
