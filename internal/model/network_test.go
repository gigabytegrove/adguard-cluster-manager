package model
import("testing";"encoding/json")
func TestServiceNetworkLifecycle(t *testing.T){
 s:=NewState()
 s.Nodes["a"]=&Node{VIPCapable:true,ClusterAddr:"192.168.0.250:8444"}
 n:=ServiceNetwork{ID:"net_0123456789abcdef",Name:"Lab",CIDR:"172.20.0.0/16",VLAN:30,Enabled:true,Links:map[string]ServiceLink{"a":{Interface:"agcm30",Parent:"ens18",Address:"172.20.1.11",Mode:"static"}}}
 if err:=s.PutNetwork(n);err!=nil{t.Fatal(err)}
 v:=VIP{ID:"vip_1",NetworkID:n.ID,Address:"172.20.0.2/16",Enabled:true,Members:[]VIPMember{{Node:"a",Interface:"agcm30"}}}
 if err:=s.CheckNetworkVIP(v);err!=nil{t.Fatal(err)}
 s.VIPs[v.ID]=&v
 raw,err:=json.Marshal(s);if err!=nil{t.Fatal(err)}
 copyState:=NewState()
 if err=json.Unmarshal(raw,copyState);err!=nil||copyState.Networks[n.ID].Links["a"].Parent!="ens18"{t.Fatal("snapshot lost network")}
 for _,ip:=range []string{"172.20.1.11/16","172.20.255.255/16","172.20.0.0/16","172.20.0.2/24","192.168.0.2/24"}{
 x:=v;x.Address=ip;if s.CheckNetworkVIP(x)==nil{t.Errorf("accepted %s",ip)}
 }
 n.Enabled=false;if s.PutNetwork(n)==nil{t.Fatal("disabled in-use network")}
}


func TestMixedParentAndAttachedVLAN(t *testing.T){
 s:=NewState()
 s.Nodes["a"]=&Node{VIPCapable:true,ClusterAddr:"192.168.0.250:8444"}
 for _,n:=range []ServiceNetwork{
  {ID:"net_0000000000000001",Name:"Thirty",CIDR:"172.20.0.0/16",VLAN:30,Enabled:true,Links:map[string]ServiceLink{"a":{Interface:"agcm30",Parent:"ens18",Address:"172.20.1.11",Mode:"static"}}},
  {ID:"net_0000000000000002",Name:"Forty",CIDR:"172.21.0.0/16",VLAN:40,Enabled:true,Links:map[string]ServiceLink{"a":{Interface:"agcm40",Parent:"ens18",Address:"172.21.1.11",Mode:"static"}}},
  {ID:"net_0000000000000003",Name:"Fifty",CIDR:"172.22.0.0/16",VLAN:50,Enabled:true,Links:map[string]ServiceLink{"a":{Interface:"ens18.50",Parent:"ens18",Address:"172.22.1.11",Mode:"attached"}}},
 }{if err:=s.PutNetwork(n);err!=nil{t.Fatal(err)}}
 n:=s.Networks["net_0000000000000003"]
 b:=n.Links["a"];b.Interface=b.Parent;n.Links=map[string]ServiceLink{"a":b}
 if s.PutNetwork(n)==nil{t.Fatal("accepted parent as attached VLAN child")}
}
