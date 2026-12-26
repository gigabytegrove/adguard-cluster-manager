package server

import (
 "context"
 _ "embed"
 "encoding/json"
 "errors"
 "fmt"
 "maps"
 "net/netip"
 "os"
 "os/exec"
 "runtime"
 "slices"
 "strings"

 "github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
 "github.com/gigabytegrove/adguard-cluster-manager/internal/model"
 "github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
 "github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

//go:embed service_network.py
var serviceScript string

func snapshotNetworks(s *model.State) map[string]model.ServiceNetwork {
 out:=map[string]model.ServiceNetwork{}
 for id,n:=range s.Networks{n.Links=maps.Clone(n.Links);out[id]=n}
 return out
}
func(a *App)serviceNetworks()(out map[string]model.ServiceNetwork){
 a.read(func(s *model.State){out=snapshotNetworks(s)})
 return
}
func(a *App)networkReady()(ok bool){
 a.read(func(s *model.State){ok=len(s.Nodes)>0;for _,n:=range s.Nodes{if !agh.AtLeast(n.Version,"1.0.4"){ok=false}}})
 return
}
func reconcileLinks(ctx context.Context,in *vip.Input)error{
 if runtime.GOOS!="linux"{return nil}
 managed:=map[string]model.ServiceNetwork{}
 for id,n:=range in.Networks{if b,ok:=n.Links[in.Node];ok&&n.Enabled&&b.Mode!="existing"{managed[id]=n}}
 var issues []error
 if _,err:=os.Stat("/run/agcm-links");len(managed)>0||err==nil{
 data,err:=json.Marshal(managed)
 if err!=nil{return err}
 cmd:=exec.CommandContext(ctx,"python3","-I","-c",serviceScript,in.Node)
 cmd.Stdin=strings.NewReader(string(data))
 if out,e:=cmd.CombinedOutput();e!=nil{issues=append(issues,fmt.Errorf("VLAN setup failed: %w %s",e,out))}
 }
 if len(in.Networks)==0{return errors.Join(issues...)}
 addrs:=platform.Addresses()
 for id,n:=range in.Networks{
 b,ok:=n.Links[in.Node]
 if !ok||!n.Enabled{continue}
 found:=false
 for _,i:=range addrs{
 p,err:=netip.ParsePrefix(i.Prefix)
 if err==nil&&i.Up&&i.Interface==b.Interface&&i.Address==b.Address&&p.Masked().String()==n.CIDR{found=true;break}
 }
 if !found{
 issues=append(issues,fmt.Errorf("%s: waiting for %s on %s",n.Name,b.Address,b.Interface))
 for j,v:=range in.VIPs{if v.NetworkID==id{in.VIPs[j].Enabled=false}}
 }
 }
 return errors.Join(issues...)
}
func cloneVIP(v model.VIP)model.VIP{v.Members=slices.Clone(v.Members);return v}
