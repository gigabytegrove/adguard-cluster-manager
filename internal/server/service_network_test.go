package server

import (
 "testing"
 "strings"

 "github.com/gigabytegrove/adguard-cluster-manager/internal/model"
 "github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
 "github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

func TestServiceVIPCreation(t *testing.T) {
 s:=model.NewState()
 n:=model.ServiceNetwork{ID:"net_1234567890abcdef",Name:"Smart Home",CIDR:"172.20.0.0/16",VLAN:30,Enabled:true,Links:map[string]model.ServiceLink{}}
 for i,id:=range []string{"dns1","dns2","dns3"} {
  s.Nodes[id]=&model.Node{ID:id,Name:id,VIPCapable:true,ClusterAddr:[]string{"192.168.0.250:8444","192.168.0.251:8444","192.168.0.252:8444"}[i]}
  n.Links[id]=model.ServiceLink{Interface:"agcm30",Parent:"ens18",Address:[]string{"172.20.1.11","172.20.1.12","172.20.1.13"}[i],Mode:"static"}
 }
 if err:=s.PutNetwork(n);err!=nil{t.Fatal(err)}
 first:=model.VIP{ID:"vip_0000000000000001",Name:"DNS 1",Address:"172.20.0.2/16",Unicast:true,AutoMembers:true,Enabled:true,VRID:53,Members:[]model.VIPMember{{Node:"dns3",Interface:"ens18"}}}
 if err:=prepareServiceVIP(&first,model.VIP{},s.Networks,s.Nodes,nil,true);err!=nil{t.Fatal(err)}
 if err:=vip.Validate(&first,s.Nodes);err!=nil{t.Fatal(err)}
 if first.NetworkID!=n.ID||len(first.Members)!=3{t.Fatalf("wrong service binding: %+v",first)}
 for _,m:=range first.Members{if m.Interface!="agcm30"{t.Fatalf("management interface leaked: %+v",m)}}
 second:=model.VIP{ID:"vip_0000000000000002",NetworkID:n.ID,Name:"DNS 2",Address:"172.20.0.3/16",Unicast:true,AutoMembers:true,Enabled:true,VRID:54}
 if err:=prepareServiceVIP(&second,model.VIP{},s.Networks,s.Nodes,[]model.VIP{first},true);err!=nil{t.Fatal(err)}
 if len(second.Members)!=3||second.Members[0].Node==first.Members[0].Node{t.Fatal("second VIP did not distribute preferred owner")}
 legacy:=model.VIP{ID:"vip_0000000000000003",Name:"LAN",Address:"192.168.0.2/24",Members:[]model.VIPMember{{Node:"dns3",Interface:"ens18"}},AutoMembers:true}
 if err:=prepareServiceVIP(&legacy,model.VIP{},s.Networks,s.Nodes,nil,true);err!=nil||legacy.NetworkID!=""||legacy.Members[0].Interface!="ens18"{t.Fatal("existing management behavior changed")}
 for _,addr:=range []string{"172.20.0.2/24","172.20.1.11/16","172.20.255.255/16","192.168.0.2/24"}{
  x:=first;x.Address=addr
  if err:=prepareServiceVIP(&x,model.VIP{},s.Networks,s.Nodes,nil,true);err==nil{t.Fatalf("accepted %s",addr)}
 }
 x:=first;x.AutoMembers=false;x.Members=[]model.VIPMember{{Node:"dns3",Interface:"ens18"}}
 if err:=prepareServiceVIP(&x,model.VIP{},s.Networks,s.Nodes,nil,true);err==nil{t.Fatal("manual management interface accepted for service network")}
}
func TestServiceReadinessAndOwnership(t *testing.T){
 n:=model.ServiceNetwork{ID:"net_1234567890abcdef",Name:"Smart Home",CIDR:"172.20.0.0/16",Enabled:true,Links:map[string]model.ServiceLink{"dns3":{Address:"172.20.1.13",Interface:"agcm30"}}}
 a:=[]platform.IfaceAddr{{Interface:"ens18",Address:"192.168.0.252",Prefix:"192.168.0.252/24",Up:true}}
 if err:=serviceAddressReady(n,"dns3",a);err==nil||!strings.Contains(err.Error(),"agcm30"){t.Fatalf("expected real VLAN requirement: %v",err)}
 a=append(a,platform.IfaceAddr{Interface:"agcm30",Address:"172.20.1.13",Prefix:"172.20.1.13/16",Up:true})
 if err:=serviceAddressReady(n,"dns3",a);err!=nil{t.Fatal(err)}
 a[1].Prefix="172.20.1.13/24"
 if serviceAddressReady(n,"dns3",a)==nil{t.Fatal("accepted wrong prefix")}
 v:=model.VIP{Enabled:true,Address:"172.20.0.2/16",Members:[]model.VIPMember{{Node:"dns3",Interface:"agcm30"}}}
 a=append(a,platform.IfaceAddr{Interface:"ens18",Address:"172.20.0.2",Prefix:"172.20.0.2/16",Up:true})
 if localVIPOwned(v,"dns3",a){t.Fatal("VIP on wrong interface reported as owned")}
 a[2].Interface="agcm30"
 if !localVIPOwned(v,"dns3",a){t.Fatal("VIP on service interface not recognized")}
}
