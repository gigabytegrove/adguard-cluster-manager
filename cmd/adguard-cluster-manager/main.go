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
  policies         List DNS policies on this cluster
  migrate          Prepare this last source node for enrollment into another cluster
  setup-recover    Verify and finish an interrupted enrollment without resetting identity
  setup-state      Report whether setup is needed, busy, complete or requires recovery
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
	case "policies":
		err = policies(args)
	case "migrate":
		err = migrate(args)
	case "setup-recover":
		err = setupRecover(args)
	case "setup-state":
		err = setupState(args)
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

type setupPrompter struct {
	r   *bufio.Reader
	err error
}

func (p *setupPrompter) line() string {
	if p.err != nil {
		return ""
	}
	s, err := p.r.ReadString('\n')
	if err != nil {
		p.err = errors.New("setup input ended; no installation was started")
		return ""
	}
	return strings.TrimRight(s, "\r\n")
}
func (p *setupPrompter) ask(q, def string) string {
	if def != "" {
		q += " [" + def + "]"
	}
	fmt.Print(q + ": ")
	s := strings.TrimSpace(p.line())
	if p.err != nil {
		return ""
	}
	if s == "" {
		return def
	}
	return s
}
func (p *setupPrompter) yes(q string, def bool) bool {
	d := map[bool]string{true: "yes", false: "no"}[def]
	for p.err == nil {
		switch strings.ToLower(p.ask(q+" (yes/no)", d)) {
		case "yes", "y":
			return true
		case "no", "n":
			return false
		}
		if p.err == nil {
			fmt.Println("Enter yes or no.")
		}
	}
	return false
}
func (p *setupPrompter) password() string {
	restore := echoOff()
	defer restore()
	s := p.line()
	fmt.Println()
	return s
}

type setupStatus struct {
	Needed, Member, VerifiedMember, RecoveryRequired, Busy, Done bool
	Error                                                        string
	Steps                                                        []server.SetupStep
}

func getSetupStatus(c *client) (setupStatus, error) {
	var s setupStatus
	err := c.do("GET", "/setup/status", nil, &s)
	return s, err
}
func setupRecover(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: agcm setup-recover")
	}
	c, err := newClient(platform.DefaultPaths())
	if err != nil {
		return err
	}
	if err = c.do("POST", "/setup/recover", nil, nil); err != nil {
		return err
	}
	fmt.Println("Verified membership and DNS; enrollment completed.")
	return nil
}

func setupState(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: agcm setup-state")
	}
	c, err := newClient(platform.DefaultPaths())
	if err != nil {
		return err
	}
	s, err := getSetupStatus(c)
	if err != nil {
		return err
	}
	switch {
	case s.Busy:
		fmt.Println("busy")
	case s.RecoveryRequired:
		fmt.Println("recovery")
	case s.VerifiedMember:
		fmt.Println("member")
	case s.Needed:
		fmt.Println("needed")
	default:
		fmt.Println("recovery")
	}
	return nil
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
	if *create && (*join != "" || *joinFile != "" || q.JoinAddress != "") {
		return errors.New("--create cannot be combined with enrollment options")
	}
	if *join != "" && *joinFile != "" {
		return errors.New("use only one of --join or --join-file")
	}
	p := platform.DefaultPaths()
	var code string
	for i := 0; ; i++ { // the service may still be starting
		if local, e := newClient(p); e == nil {
			if state, e := getSetupStatus(local); e == nil {
				if state.Busy {
					return errors.New("setup is already running; open the management interface for progress")
				}
				if state.RecoveryRequired {
					return errors.New("earlier enrollment requires recovery; do not create another cluster")
				}
				if state.VerifiedMember {
					return errors.New("this node is already a verified cluster member")
				}
			}
		}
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
		Machine         server.Inspection                         `json:"machine"`
		Discovered      []server.Discovered                       `json:"discovered"`
		MigrationTarget *struct{ ClusterName, PolicyName string } `json:"migrationTarget"`
	}
	if err = c.do("GET", "/setup/inspect", nil, &ins); err != nil {
		return err
	}
	m := ins.Machine
	q.Token = strings.TrimSpace(*join)
	if *joinFile != "" {
		if q.Token, err = readSecret("", *joinFile); err != nil {
			return err
		}
	}
	q.Token = strings.TrimSpace(q.Token)
	if *joinFile != "" && q.Token == "" {
		return errors.New("the enrollment token file is empty")
	}
	if ins.MigrationTarget != nil {
		if *create {
			return errors.New("this node is migrating and cannot create an independent cluster")
		}
		fmt.Printf("Migration destination: %s / %s\n", ins.MigrationTarget.ClusterName, ins.MigrationTarget.PolicyName)
	}
	q.Mode, q.AGH = "", "fresh"
	if *create {
		q.Mode = "create"
	}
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
		q.ConfirmCreate = *create
		if q.Mode == "join" {
			var review server.SetupJoinReview
			if err = c.do("POST", "/setup/join-preview", q, &review); err != nil {
				return err
			}
			q.JoinReview = review.Review
			fmt.Printf("Joining cluster %q (%s), DNS policy %q (%s)\n", review.ClusterName, review.ClusterID, review.PolicyName, review.PolicyID)
			if len(review.Differences) > 0 && !q.AcceptReplace {
				return errors.New("the selected policy replaces local DNS settings; use --accept-cluster-settings only after reviewing the policy")
			}
		}
	} else if err = interactive(c, &q, m, ins.Discovered, create, adopt); err != nil {
		return err
	}
	if err = c.do("POST", "/setup/run", q, nil); err != nil {
		return err
	}
	shown := map[string]bool{}
	deadline := time.Now().Add(27 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(700 * time.Millisecond)
		var s setupStatus
		if err = c.do("GET", "/setup/status", nil, &s); err != nil {
			if c2, e := newClient(p); e == nil { // the certificate changes when the node joins its cluster
				c2.setupCode = code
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
		if s.RecoveryRequired {
			return errors.New("setup requires recovery; inspect the management service before retrying")
		}
		if s.Done && s.VerifiedMember {
			fmt.Printf("\nSetup finished. Open https://%s:%s\n", m.Primary, c.port())
			return nil
		}
	}
	return errors.New("setup status timed out; inspect the management interface rather than restarting setup")
}

func interactive(c *client, q *server.SetupRequest, m server.Inspection, ds []server.Discovered, create, adopt *bool) error {
	p := &setupPrompter{r: bufio.NewReader(os.Stdin)}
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
		fmt.Println("\n1. Join an existing management cluster")
		fmt.Println("2. Create an independent management cluster")
		fmt.Println("3. Cancel setup")
		fmt.Println("For separate DNS settings in the same cluster, choose 1, then generate a token for an existing policy or a new policy under Nodes > Add node on that cluster.")
		for q.Mode == "" && p.err == nil {
			switch p.ask("Installation option", "") {
			case "1":
				q.Mode = "join"
			case "2":
				q.Mode = "create"
			case "3":
				return errors.New("cancelled; nothing was changed")
			default:
				if p.err == nil {
					fmt.Println("Choose 1, 2 or 3.")
				}
			}
		}
	}
	if p.err != nil {
		return p.err
	}
	q.NodeName = p.ask("Name of this node", m.Hostname)
	q.Address = p.ask("Address other nodes use", m.Primary)
	if q.Mode == "create" {
		q.ClusterName = p.ask("Cluster name", "Home DNS")
		q.AdminUser = p.ask("Administrator name", q.AdminUser)
		if q.AdminPassword == "" {
			fmt.Print("Administrator password (at least 10 characters): ")
			q.AdminPassword = p.password()
		}
	}
	if m.AGH.Present && !*adopt {
		*adopt = p.yes("AdGuard Home "+m.AGH.Version+" is installed. Keep it and its settings?", true)
	}
	if *adopt {
		q.AGH, q.UseResolver = "adopt", false
		q.AGHURL = p.ask("AdGuard Home web address", m.AGH.URL)
		q.AGHUser = p.ask("AdGuard Home user", q.AGHUser)
		if q.AGHPassword == "" {
			fmt.Print("AdGuard Home password: ")
			q.AGHPassword = p.password()
		}
		if q.Mode == "create" && q.Resolver {
			q.UseResolver = p.yes("Replace the present upstream servers with the local recursive resolver?", false)
		}
	} else if m.StubFix && !q.FixStub {
		q.FixStub = p.yes("Port 53 is used by systemd-resolved. Turn off its local listener?", true)
	}
	if p.err != nil {
		return p.err
	}
	if q.Mode == "join" {
		for p.err == nil {
			if q.Token == "" {
				q.Token = p.ask("Policy-specific enrollment token (or cancel)", "")
			}
			if p.err != nil {
				return p.err
			}
			if strings.EqualFold(q.Token, "cancel") {
				return errors.New("cancelled; nothing was changed")
			}
			if q.Token == "" {
				continue
			}
			q.JoinAddress = p.ask("Destination cluster address override (optional)", q.JoinAddress)
			if p.err != nil {
				return p.err
			}
			var review server.SetupJoinReview
			if err := c.do("POST", "/setup/join-preview", q, &review); err != nil {
				fmt.Println("Enrollment preview failed:", err)
			} else {
				fmt.Printf("\nDestination cluster: %s (%s)\nMembers: %s\nDNS policy: %s (%s)\n", review.ClusterName, review.ClusterID, strings.Join(review.Nodes, ", "), review.PolicyName, review.PolicyID)
				if review.NewPolicy {
					fmt.Println("The local DNS configuration will seed a separate policy in this cluster.")
				} else {
					fmt.Println("The selected existing policy will be applied to this node.")
				}
				for _, d := range review.Differences {
					fmt.Printf("\n%s\n  this node: %s\n  policy:    %s\n", d.Title, short(d.Local), short(d.Cluster))
				}
				if len(review.Differences) > 0 {
					fmt.Println("The selected policy replaces these values. A backup is saved first.")
				}
				if p.yes("Join this exact cluster with this exact DNS policy?", false) {
					q.JoinReview = review.Review
					q.AcceptReplace = len(review.Differences) > 0
					return p.err
				}
			}
			if p.err != nil {
				return p.err
			}
			if !p.yes("Try another policy-specific enrollment token?", true) {
				return errors.New("cancelled; no independent cluster was created")
			}
			q.Token, q.JoinReview, q.JoinAddress = "", "", ""
		}
		return p.err
	}
	if !p.yes("Create independent cluster "+q.ClusterName+" now? This does not join any other cluster", false) {
		if p.err != nil {
			return p.err
		}
		return errors.New("cancelled; nothing was changed")
	}
	q.ConfirmCreate = true
	return p.err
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

func migrate(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: agcm migrate (interactive)")
	}
	if err := needRoot(); err != nil {
		return err
	}
	c, err := newClient(platform.DefaultPaths())
	if err != nil {
		return err
	}
	p := &setupPrompter{r: bufio.NewReader(os.Stdin)}
	token := p.ask("Destination policy-specific enrollment token", "")
	address := p.ask("Destination address override (optional)", "")
	if p.err != nil {
		return p.err
	}
	in := map[string]string{"token": token, "joinAddress": address}
	var preview struct {
		SourceID    string
		Destination server.SetupJoinReview
	}
	if err = c.do("POST", "/migration/preview", in, &preview); err != nil {
		return err
	}
	d := preview.Destination
	fmt.Printf("Source cluster: %s\nDestination: %s (%s)\nDNS policy: %s (%s)\n", preview.SourceID, d.ClusterName, d.ClusterID, d.PolicyName, d.PolicyID)
	fmt.Print("Encrypted source backup passphrase: ")
	pass := p.password()
	fmt.Print("Repeat backup passphrase: ")
	again := p.password()
	if p.err != nil {
		return p.err
	}
	if pass != again || len(pass) < 10 {
		return errors.New("backup passphrases must match and contain at least 10 characters")
	}
	if p.ask("Type the source cluster ID to retire its management identity", "") != preview.SourceID || p.err != nil {
		return errors.New("migration cancelled")
	}
	in["sourceId"], in["review"], in["passphrase"] = preview.SourceID, d.Review, pass
	var result struct{ Backup, Next string }
	if err = c.do("POST", "/migration/prepare", in, &result); err != nil {
		return err
	}
	fmt.Println("Verified backup:", result.Backup)
	fmt.Println(result.Next)
	return nil
}

func policies(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: agcm policies")
	}
	c, err := newClient(platform.DefaultPaths())
	if err != nil {
		return err
	}
	var result struct {
		Ready    bool
		Policies []struct{ ID, Name string }
	}
	if err = c.do("GET", "/policies", nil, &result); err != nil {
		return err
	}
	for _, p := range result.Policies {
		fmt.Printf("%s\t%s\n", p.ID, p.Name)
	}
	if !result.Ready {
		fmt.Fprintln(os.Stderr, "Upgrade all cluster members before using additional policies.")
	}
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
