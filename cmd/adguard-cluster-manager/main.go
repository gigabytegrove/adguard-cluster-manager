// Command adguard-cluster-manager runs a cluster node and provides its command-line tools.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/nodecfg"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/resolver"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/server"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

const usage = `%s %s

Usage: %s <command> [options]

  setup            Install and configure this node (interactive, or with --unattended)
  status           Show cluster and node status
  token            Create an enrollment token for another node
  setup-code       Show the code that unlocks the setup page
  reset-password   Set a new password for a user
  set              Change a local setting such as a listening address
  recover-cluster  Rebuild the cluster from this node after a permanent loss of majority
  uninstall        Remove this program (see --help for data options)
  version          Show version information
  run              Run in the foreground (used by the service)
`

func main() {
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	args := os.Args[min(2, len(os.Args)):]
	var err error
	switch cmd {
	case "run":
		err = run()
	case "setup":
		err = setup(args)
	case "status":
		err = status(args)
	case "token":
		err = token(args)
	case "setup-code":
		err = setupCode()
	case "reset-password":
		err = resetPassword(args)
	case "set":
		err = set(args)
	case "recover-cluster":
		err = recoverCluster(args)
	case "uninstall":
		err = uninstall(args)
	case "self-update":
		err = selfUpdate(args)
	case "service":
		err = serviceCommand(args)
	case "version", "--version", "-v":
		fmt.Printf("%s %s (%s, built %s)\n%s %s/%s\n%s\n", brand.Name, brand.Version, brand.Commit, brand.BuildDate, runtime.Version(), runtime.GOOS, platform.Arch(), brand.Developer)
	default:
		fmt.Printf(usage, brand.Name, brand.Version, brand.Slug)
		if cmd != "" && cmd != "help" && cmd != "--help" && cmd != "-h" {
			os.Exit(2)
		}
	}
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		os.Exit(1)
	}
}

// serve runs the service until the context ends.
func serve(ctx context.Context, log *slog.Logger) error {
	a, err := server.New(platform.DefaultPaths(), log)
	if err != nil {
		return err
	}
	return a.Run(ctx)
}

func runForeground() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, slog.New(slog.NewTextHandler(os.Stderr, nil)))
}

func needRoot() error {
	if !platform.Privileged() {
		return errors.New("run this command as an administrator (with sudo on Linux)")
	}
	return nil
}

func setupCode() error {
	b, err := os.ReadFile(filepath.Join(platform.DefaultPaths().Config, "setup-code"))
	if os.IsNotExist(err) {
		return errors.New("this node is already set up, or the service has not started yet")
	}
	if err != nil {
		return err
	}
	fmt.Println(strings.TrimSpace(string(b)))
	return nil
}

func ask(r *bufio.Reader, q, def string) string {
	if def != "" {
		q += " [" + def + "]"
	}
	fmt.Print(q + ": ")
	s, _ := r.ReadString('\n')
	if s = strings.TrimSpace(s); s == "" {
		return def
	}
	return s
}
func yes(r *bufio.Reader, q string, def bool) bool {
	d := map[bool]string{true: "yes", false: "no"}[def]
	return strings.HasPrefix(strings.ToLower(ask(r, q+" (yes/no)", d)), "y")
}

func readSecret(v, file string) (string, error) {
	if file == "" {
		return v, nil
	}
	b, err := os.ReadFile(file)
	return strings.TrimRight(string(b), "\r\n"), err
}

func setup(args []string) error {
	f := flag.NewFlagSet("setup", flag.ContinueOnError)
	un := f.Bool("unattended", false, "do not ask questions")
	var q server.SetupRequest
	create, join := f.Bool("create", false, "create a new cluster"), f.String("join", "", "join a cluster with this enrollment token")
	joinFile := f.String("join-file", "", "read the enrollment token from a file")
	adopt := f.Bool("adopt", false, "use the AdGuard Home that is already installed")
	f.StringVar(&q.JoinAddress, "join-address", "", "address of a cluster member, when the token's address cannot be used")
	f.StringVar(&q.ClusterName, "cluster-name", "", "name of the new cluster")
	f.StringVar(&q.NodeName, "node-name", "", "name of this node")
	f.StringVar(&q.Address, "address", "", "address that other nodes use to reach this one")
	f.StringVar(&q.AdminUser, "admin-user", "admin", "administrator of the new cluster")
	adminFile := f.String("admin-password-file", "", "file with the administrator password")
	f.StringVar(&q.AGHURL, "adguard-url", "", "web address of the existing AdGuard Home")
	f.StringVar(&q.AGHDir, "adguard-dir", "", "directory of the existing AdGuard Home")
	f.StringVar(&q.AGHUser, "adguard-user", "", "user of the existing AdGuard Home")
	aghFile := f.String("adguard-password-file", "", "file with the existing AdGuard Home password")
	f.StringVar(&q.AGHWebHost, "adguard-web-address", "0.0.0.0", "listening address of a new AdGuard Home web page")
	f.IntVar(&q.AGHWebPort, "adguard-web-port", brand.DefaultAGHPort, "port of a new AdGuard Home web page")
	f.StringVar(&q.DNSHost, "dns-address", "0.0.0.0", "DNS listening address of a new AdGuard Home")
	f.IntVar(&q.DNSPort, "dns-port", 53, "DNS port of a new AdGuard Home")
	noRes, noVIP := f.Bool("no-resolver", false, "do not install the local recursive resolver"), f.Bool("no-failover", false, "do not install address failover")
	useRes := f.Bool("use-resolver", false, "with --adopt: replace the present upstream servers with the local resolver")
	f.BoolVar(&q.FixStub, "free-port-53", false, "turn off the systemd-resolved listener if it occupies port 53")
	f.BoolVar(&q.AcceptReplace, "accept-cluster-settings", false, "with --join --adopt: let the cluster replace differing settings")
	f.StringVar(&q.RootHints, "root-hints", "", "root hints file for a private DNS root")
	f.StringVar(&q.TrustAnchor, "trust-anchor", "", "trust anchor file for a private DNS root")
	noList := f.Bool("no-blocklist", false, "start without the AdGuard DNS filter")
	if err := f.Parse(args); err != nil {
		return err
	}
	if err := needRoot(); err != nil {
		return err
	}
	p := platform.DefaultPaths()
	var code string
	for i := 0; ; i++ { // the service may still be starting
		if b, err := os.ReadFile(filepath.Join(p.Config, "setup-code")); err == nil {
			code = strings.TrimSpace(string(b))
			if _, err := os.Stat(server.LocalAccessFile(p.Run)); err == nil {
				break
			}
		}
		if i > 40 {
			return errors.New("the service is not waiting for setup; check that it is running and not already set up")
		}
		time.Sleep(500 * time.Millisecond)
	}
	c, err := newClient(p)
	if err != nil {
		return err
	}
	c.setupCode = code
	var ins struct {
		Machine    server.Inspection   `json:"machine"`
		Discovered []server.Discovered `json:"discovered"`
	}
	if err = c.do("GET", "/setup/inspect", nil, &ins); err != nil {
		return err
	}
	m := ins.Machine
	q.Token = *join
	if *joinFile != "" {
		if q.Token, err = readSecret("", *joinFile); err != nil {
			return err
		}
	}
	q.Mode, q.AGH = "create", "fresh"
	if q.Token != "" {
		q.Mode = "join"
	}
	if *adopt {
		q.AGH = "adopt"
	}
	q.Resolver, q.Failover, q.UseResolver, q.StartBlocklist = !*noRes, !*noVIP, !*noRes && (!*adopt || *useRes), !*noList
	if q.AdminPassword, err = readSecret(os.Getenv("AGCM_ADMIN_PASSWORD"), *adminFile); err != nil {
		return err
	}
	if q.AGHPassword, err = readSecret(os.Getenv("AGCM_ADGUARD_PASSWORD"), *aghFile); err != nil {
		return err
	}
	if q.AGHURL == "" && *adopt {
		q.AGHURL = m.AGH.URL
	}
	if q.AGHUser == "" && len(m.AGH.Users) > 0 {
		q.AGHUser = m.AGH.Users[0]
	}
	if *un {
		if !*create && q.Token == "" {
			return errors.New("use --create or --join")
		}
	} else if err = interactive(c, &q, m, ins.Discovered, create, adopt); err != nil {
		return err
	}
	if err = c.do("POST", "/setup/run", q, nil); err != nil {
		return err
	}
	shown := map[string]bool{}
	for {
		time.Sleep(700 * time.Millisecond)
		var s struct {
			Busy, Done bool
			Error      string
			Steps      []server.SetupStep
		}
		if err = c.do("GET", "/setup/status", nil, &s); err != nil {
			if c2, e := newClient(p); e == nil { // the certificate changes when the node joins its cluster
				c = c2
			}
			continue
		}
		for _, x := range s.Steps {
			for _, l := range []string{x.Name, "  " + x.Detail} {
				if k := x.Name + "\x00" + l; !shown[k] && strings.TrimSpace(l) != "" {
					shown[k] = true
					fmt.Println(l)
				}
			}
		}
		if s.Busy {
			continue
		}
		if s.Error != "" {
			return errors.New(s.Error)
		}
		if s.Done {
			fmt.Printf("\nSetup finished. Open https://%s:%s\n", m.Primary, c.port())
			return nil
		}
	}
}

func interactive(c *client, q *server.SetupRequest, m server.Inspection, ds []server.Discovered, create, adopt *bool) error {
	r := bufio.NewReader(os.Stdin)
	fmt.Printf("%s setup on %s (%s)\n\n", brand.Name, m.Distro, m.Arch)
	for _, w := range append(m.Blockers, m.Warnings...) {
		fmt.Println("Note:", w)
	}
	if len(m.Blockers) > 0 {
		return errors.New("setup cannot continue")
	}
	seen := []string{}
	for _, d := range ds {
		if d.Cluster != "" && !slices.Contains(seen, d.Cluster) {
			seen = append(seen, d.Cluster)
			fmt.Printf("Found cluster %q at %s\n", d.ClusterName, d.Address)
		}
	}
	if q.Token == "" && !*create {
		fmt.Println("\nInstallation options:")
		fmt.Println("  1. Join an existing cluster and its selected DNS policy")
		fmt.Println("  2. Create an independent cluster")
		fmt.Println("  3. Cancel setup")
		fmt.Println("\nTo join with a separate DNS policy, create an enrollment token")
		fmt.Println("on the existing cluster: Nodes > Add node > DNS policy.")
		fmt.Println("Select an existing policy or Adopt as a new policy.")
		choice := "2"
		if len(seen) > 0 {
			choice = "1"
		}
		for {
			switch ask(r, "Installation option", choice) {
			case "1":
				q.Token = strings.TrimSpace(ask(r, "Policy-specific enrollment token", ""))
				if q.Token == "" {
					fmt.Println("An enrollment token is required. Select another option or enter a token.")
					continue
				}
				q.Mode = "join"
			case "2":
				q.Mode, q.Token, q.JoinAddress = "create", "", ""
				*create = true
			case "3":
				return errors.New("cancelled; nothing was changed")
			default:
				fmt.Println("Choose 1, 2 or 3.")
				continue
			}
			break
		}
	}
	q.NodeName = ask(r, "Name of this node", m.Hostname)
	q.Address = ask(r, "Address other nodes use", m.Primary)
	if q.Mode == "create" {
		q.ClusterName = ask(r, "Cluster name", "Home DNS")
		q.AdminUser = ask(r, "Administrator name", q.AdminUser)
		if q.AdminPassword == "" {
			fmt.Print("Administrator password (at least 10 characters): ")
			q.AdminPassword = hiddenLine(r)
		}
	}
	if m.AGH.Present && !*adopt {
		*adopt = yes(r, "AdGuard Home "+m.AGH.Version+" is installed. Keep it and its settings?", true)
	}
	if *adopt {
		q.AGH, q.UseResolver = "adopt", false
		q.AGHURL = ask(r, "AdGuard Home web address", m.AGH.URL)
		q.AGHUser = ask(r, "AdGuard Home user", q.AGHUser)
		if q.AGHPassword == "" {
			fmt.Print("AdGuard Home password: ")
			q.AGHPassword = hiddenLine(r)
		}
		if q.Mode == "create" && q.Resolver {
			q.UseResolver = yes(r, "Replace the present upstream servers with the local recursive resolver?", false)
		}
	} else if m.StubFix && !q.FixStub {
		q.FixStub = yes(r, "Port 53 is used by systemd-resolved. Turn off its local listener?", true)
	}
	if q.Mode == "join" {
		var p struct {
			ClusterName string              `json:"clusterName"`
			PolicyName  string              `json:"policyName"`
			NewPolicy   bool                `json:"newPolicy"`
			Nodes       []string            `json:"nodes"`
			Differences []server.Difference `json:"differences"`
		}
		if err := c.do("POST", "/setup/join-preview", q, &p); err != nil {
			return err
		}
		fmt.Printf("\nCluster %q with nodes %s\n", p.ClusterName, strings.Join(p.Nodes, ", "))
		if p.PolicyName == "" {
			p.PolicyName = "Default"
		}
		fmt.Printf("DNS policy: %s\n", p.PolicyName)
		if p.NewPolicy {
			fmt.Println("This node's DNS configuration will seed a new independent policy.")
		} else {
			fmt.Println("This node will synchronize with the selected DNS policy.")
		}
		fmt.Println("Virtual DNS addresses are configured separately for each policy.")
		for _, d := range p.Differences {
			fmt.Printf("\n%s\n  this node: %s\n  cluster:   %s\n", d.Title, short(d.Local), short(d.Cluster))
		}
		if len(p.Differences) > 0 {
			fmt.Println("\nThe cluster values will replace the values on this node. A backup is saved first.")
		}
		if !yes(r, "Join this cluster with the displayed DNS policy?", false) {
			fmt.Println("\nEnrollment declined. No DNS configuration has been changed.")
			fmt.Println("You can create an independent cluster instead.")
			if !yes(r, "Create an independent cluster?", false) {
				return errors.New("cancelled; rerun agcm setup with the correct policy token")
			}
			q.Mode, q.Token, q.JoinAddress = "create", "", ""
			q.AcceptReplace = false
			*create = true
			q.ClusterName = ask(r, "Cluster name", "Home DNS")
			q.AdminUser = ask(r, "Administrator name", q.AdminUser)
			if q.AdminPassword == "" {
				fmt.Print("Administrator password (at least 10 characters): ")
				q.AdminPassword = hiddenLine(r)
			}
			if *adopt && q.Resolver {
				q.UseResolver = yes(r, "Replace the present upstream servers with the local recursive resolver?", false)
			}
			if !yes(r, "Install this independent cluster now?", false) {
				return errors.New("cancelled; nothing was changed")
			}
			return nil
		}
		q.AcceptReplace = true
		return nil
	}
	if !yes(r, "\nInstall now?", true) {
		return errors.New("cancelled; nothing was changed")
	}
	return nil
}

func short(b json.RawMessage) string {
	if len(b) > 300 {
		return string(b[:300]) + "…"
	}
	return string(b)
}

func status(args []string) error {
	f := flag.NewFlagSet("status", flag.ContinueOnError)
	raw := f.Bool("json", false, "print the full status as JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	c, err := newClient(platform.DefaultPaths())
	if err != nil {
		return err
	}
	var v struct {
		Cluster struct {
			Name, Leader          string
			Voters, VotersOnline  int
			Nodes, Online, Quorum int
			Revision              uint64
			Writable              bool
		} `json:"cluster"`
		Nodes []struct {
			ID, Name, Role, Version string
			Online, Leader          bool
			Maintenance             bool
			Live                    *server.Live
		} `json:"nodes"`
		VIPs []struct {
			VIP    struct{ Address string }
			Owners []string
		} `json:"vips"`
	}
	if *raw {
		var x json.RawMessage
		if err = c.do("GET", "/cluster", nil, &x); err == nil {
			fmt.Println(string(x))
		}
		return err
	}
	if err = c.do("GET", "/cluster", nil, &v); err != nil {
		return err
	}
	names := map[string]string{}
	for _, n := range v.Nodes {
		names[n.ID] = n.Name
	}
	st := "accepting changes"
	if !v.Cluster.Writable {
		st = "NO MAJORITY: DNS works, changes are paused"
	}
	fmt.Printf("Cluster %s: %s\nRevision %d, %d of %d nodes online, %d of %d voters online (majority is %d)\n\n", v.Cluster.Name, st, v.Cluster.Revision, v.Cluster.Online, v.Cluster.Nodes, v.Cluster.VotersOnline, v.Cluster.Voters, v.Cluster.Quorum)
	fmt.Printf("%-20s %-9s %-8s %-8s %-10s %s\n", "NODE", "STATE", "ROLE", "DNS", "SYNC", "VERSION")
	for _, n := range v.Nodes {
		s, dns, sync := "offline", "unknown", "unknown"
		if n.Online {
			s, dns, sync = "online", "failing", n.Live.Sync.Status
			if n.Live.AGH.DNSOK {
				dns = "ok"
			}
		}
		if n.Maintenance {
			s = "service"
		}
		role := n.Role
		if n.Leader {
			role = "leader"
		}
		fmt.Printf("%-20s %-9s %-8s %-8s %-10s %s\n", n.Name, s, role, dns, sync, n.Version)
	}
	for _, x := range v.VIPs {
		o := []string{}
		for _, i := range x.Owners {
			o = append(o, names[i])
		}
		if len(o) == 0 {
			o = []string{"nobody"}
		}
		fmt.Printf("\nVirtual address %s held by %s", x.VIP.Address, strings.Join(o, ", "))
	}
	fmt.Println()
	return nil
}

func token(args []string) error {
	f := flag.NewFlagSet("token", flag.ContinueOnError)
	min := f.Int("minutes", 60, "how long the token stays valid")
	role := f.String("role", "", "voter or nonvoter; automatic when empty")
	policy := f.String("policy", "default", "existing DNS policy ID")
	newPolicy := f.String("new-policy", "", "adopt the joining node as a new DNS policy")
	if err := f.Parse(args); err != nil {
		return err
	}
	c, err := newClient(platform.DefaultPaths())
	if err != nil {
		return err
	}
	var v struct{ Token, ExpiresAt string }
	if strings.TrimSpace(*newPolicy) != "" && *policy != "default" {
		return errors.New("--policy and --new-policy cannot be combined")
	}
	if err = c.do("POST", "/enroll-tokens", map[string]any{
		"minutes":       *min,
		"role":          *role,
		"policyId":      *policy,
		"newPolicyName": strings.TrimSpace(*newPolicy),
	}, &v); err != nil {
		return err
	}
	fmt.Println(v.Token)
	fmt.Fprintln(os.Stderr, "Valid once, until", v.ExpiresAt)
	return nil
}

func resetPassword(args []string) error {
	f := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	user, file := f.String("user", "admin", "user name"), f.String("password-file", "", "file with the new password")
	role := f.String("role", "admin", "role of the user")
	if err := f.Parse(args); err != nil {
		return err
	}
	c, err := newClient(platform.DefaultPaths())
	if err != nil {
		return err
	}
	pass, err := readSecret("", *file)
	if err != nil {
		return err
	}
	if pass == "" {
		fmt.Print("New password: ")
		pass = hiddenLine(bufio.NewReader(os.Stdin))
	}
	if err = c.do("PUT", "/users/"+*user, map[string]any{"role": *role, "password": pass, "disabled": false, "resetMFA": true}, nil); err == nil {
		fmt.Println("The password was changed, two-step sign-in was turned off for this user, and existing sessions were ended.")
	}
	return err
}

func set(args []string) error {
	keys := "web-address, cluster-address, web-certificate, web-key, virtual-addresses (on/off)"
	if len(args) != 2 {
		return errors.New("usage: set <name> <value>. Names: " + keys)
	}
	if err := needRoot(); err != nil {
		return err
	}
	c, err := nodecfg.Load(platform.DefaultPaths().Config)
	if err != nil {
		return err
	}
	v := args[1]
	switch args[0] {
	case "web-address":
		c.MgmtListen = v
	case "cluster-address":
		if c.ClusterID != "" {
			return errors.New("the cluster port cannot be changed after setup")
		}
		c.ClusterListen = v
	case "web-certificate":
		c.TLSCert = v
	case "web-key":
		c.TLSKey = v
	case "virtual-addresses":
		c.VIPDisabled = v == "off"
	default:
		return errors.New("unknown name. Use one of: " + keys)
	}
	if err = c.Save(); err != nil {
		return err
	}
	fmt.Println("Saved. Restart the service to apply it.")
	return nil
}

func recoverCluster(args []string) error {
	f := flag.NewFlagSet("recover-cluster", flag.ContinueOnError)
	confirm := f.String("confirm", "", "type the node identifier of this node to confirm")
	if err := f.Parse(args); err != nil {
		return err
	}
	if err := needRoot(); err != nil {
		return err
	}
	p := platform.DefaultPaths()
	c, err := nodecfg.Load(p.Config)
	if err != nil {
		return err
	}
	if c.ClusterID == "" {
		return errors.New("this node does not belong to a cluster")
	}
	ctx := context.Background()
	if platform.Service(ctx, brand.Slug).Active {
		return errors.New("stop the service first, on this node and on every other node that may still run")
	}
	if *confirm != c.NodeID {
		return fmt.Errorf(`this rebuilds the cluster with only this node.

Use it only when a majority of voting nodes is permanently lost. Every other node
is revoked and must be set up again to rejoin, so an old majority that comes back
cannot run beside the recovered cluster. DNS on those nodes keeps working.

To continue: %s recover-cluster --confirm %s`, brand.Slug, c.NodeID)
	}
	st, err := consensus.Recover(c.NodeID, p.Raft(), c.ClusterAddr, time.Now().UTC())
	if err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(p.Data, "state.json"))
	b, _ := json.Marshal(st)
	if err = os.WriteFile(filepath.Join(p.Data, "state.json"), b, 0o600); err != nil {
		return err
	}
	fmt.Printf("Recovered cluster %q at revision %d (generation %d). Start the service again.\n", st.Cluster.Name, st.Revision, st.Cluster.Generation)
	return nil
}

func uninstall(args []string) error {
	f := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	purge := f.Bool("purge", false, "delete cluster membership, backups and history")
	rmAGH := f.Bool("remove-adguard", false, "also remove an AdGuard Home that setup installed, with its data")
	rmRes := f.Bool("remove-resolver", false, "also remove the managed recursive resolver")
	keepProg := f.Bool("packaged", false, "called by a package manager, which removes the program files itself")
	if err := f.Parse(args); err != nil {
		return err
	}
	if err := needRoot(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	p := platform.DefaultPaths()
	c, err := nodecfg.Load(p.Config)
	if err != nil {
		return err
	}
	_ = platform.Control(ctx, brand.Slug, "stop")
	_ = platform.RemoveUnit(ctx, vip.Unit)
	if *rmRes && !*rmAGH && c.Resolver.Managed {
		fmt.Println("Warning: AdGuard Home may still use the resolver that is being removed.")
	}
	if *rmAGH && c.AGH.Installed {
		if err = agh.Uninstall(ctx, c.AGH.Binary, c.AGH.WorkDir, false); err != nil {
			fmt.Println("AdGuard Home:", err)
		}
		if runtime.GOOS == "linux" {
			if os.Remove("/etc/systemd/resolved.conf.d/adguard-cluster-manager.conf") == nil {
				_ = platform.Control(ctx, "systemd-resolved.service", "restart")
			}
		}
	}
	if *rmRes && c.Resolver.Managed {
		if runtime.GOOS == "windows" {
			_ = platform.Control(ctx, "unbound", "stop")
			_, _ = platform.Run(ctx, c.Resolver.Binary, "-w", "remove")
			_ = os.RemoveAll(filepath.Dir(c.Resolver.Binary))
		} else {
			_ = platform.RemoveUnit(ctx, resolver.Unit)
			_ = os.RemoveAll("/etc/unbound/" + brand.Short)
			_ = os.RemoveAll("/var/lib/unbound/" + brand.Short)
		}
	}
	if *purge {
		for _, d := range []string{p.Config, p.Data, p.Run, p.Log} {
			_ = os.RemoveAll(d)
		}
		fmt.Println("Local data was deleted. If this node was a cluster member, remove it on the Nodes page of another node.")
	} else {
		fmt.Println("Kept: " + p.Config + " and " + p.Data)
	}
	if !*keepProg {
		return removeProgram(ctx)
	}
	return nil
}
