package vip

import (
 "os"
 "path/filepath"
 "testing"
 "fmt"

 "github.com/gigabytegrove/adguard-cluster-manager/internal/model"
 "github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
)

// The release builder exports the actual generated configurations, then a
// disposable Linux network namespace executes them with the real Keepalived
// binary and agcm-dnscheck helper. Normal unit tests do not require privileges.
func TestRenderVLANLab(t *testing.T){
 out:=os.Getenv("AGCM_VLAN_LAB_OUTPUT")
 if out==""{t.Skip("export only for the disposable VLAN lab")}
 n:=model.ServiceNetwork{ID:"net_1234567890abcdef",Name:"Smart Home",CIDR:"172.20.0.0/16",VLAN:30,Enabled:true,Links:map[string]model.ServiceLink{}}
 peers:=map[string]string{}
 ids:=[]string{"a","b","c"}
 for i,id:=range ids{
  peers[id]=fmt.Sprintf("192.0.2.%d",11+i)
  n.Links[id]=model.ServiceLink{Interface:"agcm30",Parent:"ens18",Address:fmt.Sprintf("172.20.1.%d",11+i),Mode:"static"}
 }
 var groups []model.VIP
 for i:=0;i<4;i++{
  network,iface,address:="","ens18",fmt.Sprintf("192.0.2.%d/24",2+i)
  if i>=2{network,iface,address=n.ID,"agcm30",fmt.Sprintf("172.20.0.%d/16",i)}
  v:=model.VIP{ID:fmt.Sprintf("vip_lab%d",i),Name:fmt.Sprintf("DNS %d",i),NetworkID:network,Address:address,VRID:53+i%2,Enabled:true,Unicast:true,Preempt:true,CheckSeconds:1,Rise:1,Fall:1,AdvertMs:1000}
  for j:=0;j<len(ids);j++{v.Members=append(v.Members,model.VIPMember{Node:ids[(j+i%2)%len(ids)],Interface:iface})}
  Rank(&v);groups=append(groups,v)
 }
 for _,id:=range ids{
  k:=Keepalived{Helper:"/usr/bin/agcm-dnscheck",Paths:platform.Paths{Data:"/tmp/agcm-lab/"+id}}
  in:=Input{Node:id,Networks:map[string]model.ServiceNetwork{n.ID:n},VIPs:append([]model.VIP{},groups...),PeerIP:peers,CheckAddr:"127.0.0.1:53"}
  if err:=in.validateService();err!=nil{t.Fatal(err)}
  if err:=os.WriteFile(filepath.Join(out,id+".conf"),[]byte(k.Render(in)),0600);err!=nil{t.Fatal(err)}
 }
}
