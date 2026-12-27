package server

import (
 "context"
 _ "embed"
 "encoding/json"
 "errors"
 "fmt"
 "maps"
 "net/netip"
 "net"
 "time"
 "sync"
 "os"
 "os/exec"
 "runtime"
 "slices"
 "strings"

 "github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
 "github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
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
 a.read(func(s *model.State){ok=len(s.Nodes)>0;for _,n:=range s.Nodes{if !agh.AtLeast(n.Version,"1.0.6"){ok=false}}})
 return
}
// serviceAddressReady checks the assigned address, prefix and interface, not
// an arbitrary address in the subnet or the management interface.
func serviceAddressReady(n model.ServiceNetwork,node string,addrs []platform.IfaceAddr) error {
 b,ok:=n.Links[node]
 if !ok || !n.Enabled {return fmt.Errorf("%s: service network is disabled or node is not assigned",n.Name)}
 for _,i:=range addrs {
  p,err:=netip.ParsePrefix(i.Prefix)
  if err==nil&&i.Up&&i.Interface==b.Interface&&i.Address==b.Address&&p.Masked().String()==n.CIDR{
   if i.Kind=="vlan"&&n.VLAN!=0&&i.VLAN!=n.VLAN{return fmt.Errorf("%s: %s carries VLAN %d, requested VLAN %d",n.Name,i.Interface,i.VLAN,n.VLAN)}
   if b.Mode=="attached"&&i.Kind=="vlan"&&i.Parent!=""&&i.Parent!=b.Parent{return fmt.Errorf("%s: %s is attached to %s, not %s",n.Name,i.Interface,i.Parent,b.Parent)}
   return nil
  }
 }
 return fmt.Errorf("%s: waiting for %s on %s with prefix %s",n.Name,b.Address,b.Interface,n.CIDR)
}

func prepareServiceVIP(v *model.VIP,old model.VIP,networks map[string]model.ServiceNetwork,nodes map[string]*model.Node,groups []model.VIP,creating bool)error{
 // Older clients may submit the old management default. Only automatic new
 // VIPs may be resolved to a known configured service network.
 if v.NetworkID==""&&creating&&v.AutoMembers{
  if n,ok:=model.MatchServiceNetwork(networks,v.Address);ok{
   v.NetworkID=n.ID
   v.Members=nil
  }
 }
 if v.NetworkID==""{return nil}
 n,ok:=networks[v.NetworkID]
 if !ok{return fmt.Errorf("select an existing service network")}
 if v.AutoMembers&&(creating||old.NetworkID!=v.NetworkID||!old.AutoMembers){
  offset:=0
  for _,x:=range groups{if x.ID!=v.ID&&x.NetworkID==n.ID{offset++}}
  if err:=model.BindServiceVIP(v,n,nodes,offset);err!=nil{return err}
 }
 return n.CheckVIP(*v)
}
func sameVIPBindings(a,b []model.VIPMember)bool{
 if len(a)!=len(b){return false}
 for _,m:=range a{if !slices.ContainsFunc(b,func(x model.VIPMember)bool{return x.Node==m.Node&&x.Interface==m.Interface}){return false}}
 return true
}

type serviceCheckRequest struct {ID string `json:"id"`; Peers []string `json:"peers,omitempty"`; FreeVIP string `json:"freeVip,omitempty"`}
type serviceCheck struct {Ready bool `json:"ready"`; Error string `json:"error,omitempty"`; At int64 `json:"at"`}

func(a *App)checkService(ctx context.Context,q serviceCheckRequest)serviceCheck{
 result:=serviceCheck{At:time.Now().UnixMilli()}
 fail:=func(e error)serviceCheck{result.Error=e.Error();return result}
 n,ok:=a.serviceNetworks()[q.ID]
 if !ok{return fail(errors.New("service network not yet replicated"))}
 node:=a.Cfg.NodeID
 b:=n.Links[node]
 if err:=serviceAddressReady(n,node,platform.DescribeInterfaces(ctx,platform.Addresses()));err!=nil{return fail(err)}
 vipState.Lock(); issue:=vipState.networkErrors[n.ID];vipState.Unlock()
 if issue!=""{return fail(errors.New(issue))}
 if b.Mode!="existing"&&b.Mode!="attached" {
  // A matching IP alone does not establish that the managed isolation rules were installed.
  if _,err:=platform.Run(ctx,"nft","list","table","inet","agcm_"+n.ID[4:]);err!=nil{return fail(fmt.Errorf("%s: managed VLAN firewall is not ready: %w",n.Name,err))}
 }
 // Validate the same DNS port clients will use, on the real service address.
 for _,transport:=range []string{"udp","tcp"}{
  c,cancel:=context.WithTimeout(ctx,2*time.Second)
  err:=dnsprobe.HealthProtocol(c,net.JoinHostPort(b.Address,"53"),a.healthFallback(),transport)
  cancel()
  if err!=nil{return fail(fmt.Errorf("%s DNS on %s (%s): %w",n.Name,b.Address,transport,err))}
 }
 // IPv4 ARP on the selected interface proves direct L2 adjacency, not routing.
 // For IPv6 existing links the administrator must verify neighbor/VRRP reachability.
 for _,id:=range q.Peers{
  if id==node{continue}
  peer,ok:=n.Links[id]
  if !ok{return fail(fmt.Errorf("node %s is not assigned to %s",id,n.Name))}
  ip,err:=netip.ParseAddr(peer.Address)
  if err!=nil{return fail(err)}
  if !ip.Is4(){continue}
  macs,err:=platform.ProbeARP(b.Interface,ip,600*time.Millisecond)
  if err!=nil{return fail(fmt.Errorf("%s: peer %s ARP: %w",n.Name,peer.Address,err))}
  if len(macs)!=1{return fail(fmt.Errorf("%s: expected one ARP responder for peer %s on %s, found %d; check VLAN trunk and addresses",n.Name,peer.Address,b.Interface,len(macs)))}
 }
 if q.FreeVIP!=""{
  p,err:=netip.ParsePrefix(q.FreeVIP)
  if err!=nil||p.Masked().String()!=n.CIDR{return fail(errors.New("invalid service VIP for address conflict check"))}
  if p.Addr().Is4(){
   macs,err:=platform.ProbeARP(b.Interface,p.Addr(),600*time.Millisecond)
   if err!=nil{return fail(err)}
   if len(macs)>0{return fail(fmt.Errorf("%s already responds on %s",p.Addr(),b.Interface))}
  }
 }
 result.Ready=true
 return result
}
func(a *App)verifyServiceVIP(ctx context.Context,v model.VIP)error{
 q:=serviceCheckRequest{ID:v.NetworkID}
 a.read(func(s *model.State){if old:=s.VIPs[v.ID];old==nil||!old.Enabled||old.Address!=v.Address{q.FreeVIP=v.Address}})
 for _,m:=range v.Members{q.Peers=append(q.Peers,m.Node)}
 errs:=make([]error,len(v.Members))
 var wg sync.WaitGroup
 for i,m:=range v.Members{
  wg.Go(func(){
   c,cancel:=context.WithTimeout(ctx,15*time.Second);defer cancel()
   var result serviceCheck
   err:=a.call(c,m.Node,"network.check",q,&result)
   if err==nil&&!result.Ready{err=errors.New(result.Error)}
   if err!=nil{errs[i]=fmt.Errorf("%s: %w",a.nodeName(m.Node),err)}
  })
 }
 wg.Wait()
 return errors.Join(errs...)
}

var dependencySetup struct {
 sync.Mutex
 last time.Time
 err error
}
func serviceDependencies(ctx context.Context,networks map[string]model.ServiceNetwork,node string)error{
 if len(networks)==0{return nil}
 packages:=map[string]string{"python3":"python3","ip":"iproute2","nft":"nftables","arping":"iputils-arping"}
 if platform.PackageManager()=="dnf"{packages["ip"]="iproute";packages["arping"]="iputils"}
 for _,n:=range networks{if n.Links[node].Mode=="dhcp"{packages["busybox"]="busybox"}}
 var missing []string
 for command,pkg:=range packages{if platform.Which(command)==""{missing=append(missing,pkg)}}
 if len(missing)==0{return nil}
 slices.Sort(missing)
 if os.Getenv("AGCM_CONTAINER")=="1"||platform.PackageManager()==""{return fmt.Errorf("missing service network dependencies: %s",strings.Join(missing,", "))}
 dependencySetup.Lock();defer dependencySetup.Unlock()
 if time.Since(dependencySetup.last)<5*time.Minute&&dependencySetup.err!=nil{return dependencySetup.err}
 dependencySetup.last=time.Now()
 _,err:=platform.InstallPackages(ctx,false,missing...)
 if err!=nil{err=fmt.Errorf("install required VLAN tools (%s): %w",strings.Join(missing,", "),err)}
 dependencySetup.err=err
 return err
}

func reconcileLinks(ctx context.Context,in *vip.Input)(map[string]string,error){
 blocked:=map[string]string{}
 if runtime.GOOS!="linux"{return blocked,nil}
 managed:=map[string]model.ServiceNetwork{}
 for id,n:=range in.Networks{if b,ok:=n.Links[in.Node];ok&&n.Enabled&&b.Mode!="existing"{managed[id]=n}}
 var issues []error
 depErr:=serviceDependencies(ctx,managed,in.Node)
 // A missing DHCP-only tool must not suppress healthy static VLANs. Let
 // the controller report the failing DHCP network separately.
 baseReady:=true
 for _,cmd:=range []string{"python3","ip","nft","arping"}{if platform.Which(cmd)==""{baseReady=false}}
 if depErr!=nil&&!baseReady{
  for id:=range managed{blocked[id]=depErr.Error()}
 } else if _,err:=os.Stat("/run/agcm-links");len(managed)>0||err==nil{
  data,err:=json.Marshal(managed)
  if err!=nil{return blocked,err}
  cmd:=exec.CommandContext(ctx,"python3","-I","-c",serviceScript,in.Node)
  cmd.Stdin=strings.NewReader(string(data))
  var stderr strings.Builder
  cmd.Stderr=&stderr
  out,e:=cmd.Output()
  if e!=nil{
   // A structured failure isolates the affected network. If the controller
   // itself failed, conservatively withhold only managed service VIPs.
   if json.Unmarshal(out,&blocked)!=nil||len(blocked)==0{
    blocked=map[string]string{}
    for id:=range managed{blocked[id]=fmt.Sprintf("VLAN setup failed: %v %s",e,stderr.String())}
   }
   if len(blocked)==0{issues=append(issues,fmt.Errorf("VLAN cleanup failed: %w %s",e,stderr.String()))}
  }
 }
 addrs:=platform.DescribeInterfaces(ctx,platform.Addresses())
 for id,n:=range in.Networks{
  if _,ok:=n.Links[in.Node];!ok||!n.Enabled{continue}
  if err:=serviceAddressReady(n,in.Node,addrs);err!=nil&&blocked[id]==""{blocked[id]=err.Error()}
 }
 for id,msg:=range blocked{
  issues=append(issues,fmt.Errorf("%s: %s",id,msg))
  for j,v:=range in.VIPs{if v.NetworkID==id{in.VIPs[j].Enabled=false}}
 }
 return blocked,errors.Join(issues...)
}
func cloneVIP(v model.VIP)model.VIP{v.Members=slices.Clone(v.Members);return v}


// Only an address on the member's assigned interface counts as ownership.
func localVIPOwned(v model.VIP,node string,addrs []platform.IfaceAddr)bool{
 if !v.Enabled{return false}
 p,err:=netip.ParsePrefix(v.Address);if err!=nil{return false}
 for _,m:=range v.Members{if m.Node==node{
  for _,i:=range addrs{if i.Up&&i.Interface==m.Interface&&i.Address==p.Addr().String(){return true}}
 }}
 return false
}
