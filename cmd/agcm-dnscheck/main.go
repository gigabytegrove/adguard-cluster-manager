// Command agcm-dnscheck is the small helper that Keepalived runs. It works without
// the main application, so failover never depends on it.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: agcm-dnscheck check|reach|notify")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "check":
		f := flag.NewFlagSet("check", flag.ExitOnError)
		addr, name := f.String("addr", "127.0.0.1:53", "AdGuard Home address"), f.String("name", "", "name to resolve when the managed resolver is absent")
		both := f.Bool("both",false,"require both UDP and TCP DNS")
        _ = f.Parse(os.Args[2:])
		c, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
		defer cancel()
		if err := dnsprobe.Health(c, *addr, *name); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
        if *both {
            if err := dnsprobe.HealthProtocol(c,*addr,*name,"tcp"); err != nil {fmt.Fprintln(os.Stderr,err);os.Exit(1)}
        }
	case "reach":
		f := flag.NewFlagSet("reach", flag.ExitOnError)
		list := f.String("servers", "", "comma-separated DNS servers")
		_ = f.Parse(os.Args[2:])
		s := strings.Split(*list, ",")
		rand.Shuffle(len(s), func(i, j int) { s[i], s[j] = s[j], s[i] })
		for i := 0; i < min(3, len(s)); i++ {
			c, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
			r := dnsprobe.Query(c, s[i], ".", "SOA", "udp", false)
			cancel()
			if r.Error == "" {
				return
			}
		}
		os.Exit(1)
	case "notify": // notify <dir> INSTANCE <name> <state> <priority>
		if len(os.Args) < 6 {
			os.Exit(2)
		}
		b, _ := json.Marshal(map[string]any{"ts": time.Now().UnixMilli(), "instance": os.Args[4], "state": os.Args[5]})
		p := filepath.Join(os.Args[2], "events.jsonl")
		if s, err := os.Stat(p); err == nil && s.Size() > 1<<20 {
			return // the history file is bounded even if nobody collects it
		}
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = f.Write(append(b, '\n'))
			f.Close()
		}
	default:
		os.Exit(2)
	}
}

