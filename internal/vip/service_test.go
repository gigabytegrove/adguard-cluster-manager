package vip

import (
 "strings"
 "testing"
 "github.com/gigabytegrove/adguard-cluster-manager/internal/model"
)
func TestServicePeersAndHealth(t *testing.T){
 n:=model.ServiceNetwork{ID:"net_1234567812345678",Enabled:true,CIDR:"172.20.0.0/16",Links:map[string]model.ServiceLink{
 "a":{Interface:"eth1",Address:"172.20.1.21"},"b":{Interface:"v30",Address:"172.20.1.22"},
 }}
 v:=model.VIP{ID:"vip_test",NetworkID:n.ID,Address:"172.20.0.2/16",VRID:9,Enabled:true,Unicast:true,CheckSeconds:2,Rise:3,Fall:2,AdvertMs:1000,Members:[]model.VIPMember{{Node:"a",Interface:"eth1",Priority:200},{Node:"b",Interface:"v30",Priority:190}}}
 in:=Input{Node:"a",Networks:map[string]model.ServiceNetwork{n.ID:n},VIPs:[]model.VIP{v},PeerIP:map[string]string{"a":"192.168.0.250","b":"192.168.0.251"},CheckAddr:"127.0.0.1:53"}
 if err:=in.validateService();err!=nil{t.Fatal(err)}
 k:=Keepalived{Helper:"/usr/bin/agcm-dnscheck"}
 conf:=k.Render(in)
 for _,s:=range []string{"interface eth1","unicast_src_ip 172.20.1.21","172.20.1.22","check --both --addr 172.20.1.21:53","172.20.0.2/16 dev eth1"}{if !strings.Contains(conf,s){t.Fatalf("missing %s in %s",s,conf)}}
 if strings.Contains(conf,"192.168.0."){t.Fatal("management peer leaked")}
 for _,ip:=range []string{"","192.168.0.251","172.20.1.21","172.20.0.2"}{
 n.Links["b"]=model.ServiceLink{Interface:"v30",Address:ip}
 if in.validateService()==nil{t.Errorf("accepted %q",ip)}
 }
}

