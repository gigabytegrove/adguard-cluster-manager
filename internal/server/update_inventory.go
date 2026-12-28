package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
)

// releaseTarget is shared across the entire inventory response.
// Installed versions remain specific to each cluster member.
type releaseTarget struct {
	Version string
	URL     string
	Error   string
}

type inventoryTargets struct {
	Manager releaseTarget
	AdGuard releaseTarget
}

// discoverInventoryTargets reads each official release source once.
// The two independent requests run concurrently.
func discoverInventoryTargets(ctx context.Context) inventoryTargets {
	var targets inventoryTargets
	var wg sync.WaitGroup

	wg.Add(2)

	go func() {
		defer wg.Done()
		r, err := latestManager(ctx)
		if err != nil {
			targets.Manager.Error = err.Error()
			return
		}
		targets.Manager.Version = strings.TrimPrefix(r.Tag, "v")
		targets.Manager.URL = r.URL
		if targets.Manager.Version == "" {
			targets.Manager.Error = "The release source returned no version"
		}
	}()

	go func() {
		defer wg.Done()
		r, err := agh.Latest(ctx)
		if err != nil {
			targets.AdGuard.Error = err.Error()
			return
		}
		targets.AdGuard.Version = strings.TrimPrefix(r.Version, "v")
		targets.AdGuard.URL = r.URL
		if targets.AdGuard.Version == "" {
			targets.AdGuard.Error = "The release source returned no version"
		}
	}()

	wg.Wait()
	return targets
}

// reconcileInventoryComponent replaces stale remote release metadata.
// It never changes the installed version or package ownership.
func reconcileInventoryComponent(c Component, target releaseTarget) Component {
	c.Update = false
	c.Major = false
	c.Available = ""
	c.URL = ""

	if target.Error != "" || target.Version == "" {
		c.Notes = "The shared release source could not be read"
		if target.Error != "" {
			c.Notes += ": " + target.Error
		}
		return c
	}

	c.Available = target.Version
	c.URL = target.URL

	if c.Installed == "" {
		c.Notes = "The installed version could not be determined"
		return c
	}

	c.Update = !agh.AtLeast(c.Installed, c.Available)
	c.Major = c.Update && major(c.Available) != major(c.Installed)

	if c.Supported {
		c.Notes = ""
	}

	return c
}

// clusterUpdateInventory is used by both the UI and the rolling planner.
// A release source failure is represented as unknown, never up to date.
func (a *App) clusterUpdateInventory(ctx context.Context, refresh bool) []Reply[[]Component] {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var targets inventoryTargets
	var replies []Reply[[]Component]
	var wg sync.WaitGroup

	wg.Add(2)

	go func() {
		defer wg.Done()
		targets = a.releaseTargets.get(ctx, refresh, discoverInventoryTargets)
	}()

	go func() {
		defer wg.Done()
		replies = fan[[]Component](a, ctx, nil, "updates", map[string]bool{
			"refresh": refresh,
		})
	}()

	wg.Wait()

	for i := range replies {
		if !replies[i].OK {
			continue
		}

		components := append([]Component(nil), replies[i].Data...)
		managerFound := false

		for j, c := range components {
			switch c.Key {
			case "manager":
				managerFound = true
				components[j] = reconcileInventoryComponent(c, targets.Manager)
			case "adguard":
				components[j] = reconcileInventoryComponent(c, targets.AdGuard)
			}
		}

		if !managerFound {
			replies[i].OK = false
			replies[i].Error = fmt.Sprintf(
				"%s did not report its installed manager version",
				replies[i].Name,
			)
			continue
		}

		replies[i].Data = components
	}

	return replies
}

// validateUpdateInventory rejects partial or ambiguous cluster inventories.
// No plan is persisted and no node enters maintenance when this fails.
func validateUpdateInventory(
	replies []Reply[[]Component],
	expected []string,
	keys []string,
	allowMajor bool,
) error {
	if len(expected) == 0 {
		return fmt.Errorf("the cluster has no registered nodes")
	}
	if len(keys) == 0 {
		return fmt.Errorf("select at least one update component")
	}

	valid := []string{"manager", "adguard", "unbound", "keepalived", "os", "reboot"}
	for _, key := range keys {
		if !slices.Contains(valid, key) {
			return fmt.Errorf("unknown update component %q", key)
		}
	}

	seen := make(map[string]bool, len(expected))
	targets := make(map[string]string)

	for _, reply := range replies {
		if !slices.Contains(expected, reply.Node) {
			return fmt.Errorf("cluster membership changed; check for updates again")
		}
		if seen[reply.Node] {
			return fmt.Errorf("%s returned duplicate inventory", reply.Name)
		}
		seen[reply.Node] = true

		if !reply.OK {
			return fmt.Errorf("%s: update inventory unavailable: %s",
				reply.Name, reply.Error)
		}

		for _, key := range keys {
			count := 0
			var component Component
			for _, c := range reply.Data {
				if c.Key == key {
					count++
					component = c
				}
			}

			if count > 1 {
				return fmt.Errorf("%s: duplicate %s inventory", reply.Name, key)
			}

			if count == 0 {
				if key == "manager" || isOSAction(key) {
					return fmt.Errorf("%s: missing %s inventory; check again",
						reply.Name, key)
				}
				// Optional components need not exist on every node.
				continue
			}

			if !component.Supported {
				if key == "manager" || isOSAction(key) {
					return fmt.Errorf("%s: %s cannot be updated here",
						reply.Name, key)
				}
				continue
			}

			if isOSAction(key) {
				continue
			}

			if strings.TrimSpace(component.Installed) == "" ||
				strings.TrimSpace(component.Available) == "" {
				return fmt.Errorf(
					"%s: incomplete %s version inventory; check for updates again",
					reply.Name, key,
				)
			}

			if key == "manager" || key == "adguard" {
				if target, exists := targets[key]; exists &&
					target != component.Available {
					return fmt.Errorf(
						"inconsistent %s release targets; check for updates again",
						key,
					)
				}
				targets[key] = component.Available

				wantUpdate := !agh.AtLeast(component.Installed, component.Available)
				if component.Update != wantUpdate {
					return fmt.Errorf("%s: inconsistent %s eligibility",
						reply.Name, key)
				}
			}

			if component.Update && component.Major && !allowMajor {
				return fmt.Errorf(
					"%s: %s requires explicit major-upgrade approval",
					reply.Name, key,
				)
			}
		}
	}

	for _, id := range expected {
		if !seen[id] {
			return fmt.Errorf("node %s did not return inventory; check again", id)
		}
	}
	return nil
}
