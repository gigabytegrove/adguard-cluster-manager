"""Only run in a disposable network namespace with --network none."""
import json
from pathlib import Path
import os
import subprocess
import sys

def call(*args,data=None,ok=True):
    r=subprocess.run(args,input=data,text=True,capture_output=True)
    if ok and r.returncode:
        raise RuntimeError((args,r.stderr))
    return r
def ip(*args):
    return call('ip',*args).stdout
def apply(state,ok=True):
    return call('python3','-I','/tmp/network.py','a',data=json.dumps(state),ok=ok)

assert os.getenv('AGCM_TEST')=='disposable'
assert {x['ifname'] for x in json.loads(ip('-j','link'))}=={'lo'}
ip('link','add','eth0','type','veth','peer','name','other')
for link in ['eth0','other']:
    ip('link','set',link,'up')
ip('addr','add','192.0.2.12/24','dev','eth0')
key='net_0000000000000001'
b=dict(interface='agcm30',address='172.20.1.11',parent='eth0',mode='static')
state={key:dict(cidr='172.20.0.0/16',vlan=30,links={'a':b})}
# A single parent carries untagged management and several unrelated tags.
key2='net_0000000000000002'
b2=dict(interface='agcm40',address='172.21.1.11',parent='eth0',mode='static')
both={**state,key2:dict(cidr='172.21.0.0/16',vlan=40,links={'a':b2})}
apply(both)
apply(both)
assert '172.21.1.11/16' in ip('addr','show','dev','agcm40')
assert '192.0.2.12/24' in ip('addr','show','dev','eth0')
apply(state)
assert 'agcm40' not in ip('link')
assert '172.20.1.11/16' in ip('addr','show','dev','agcm30')
table='agcm_0000000000000001'
def rules():
    return call('nft','-a','list','chain','inet',table,'input').stdout
assert 'ip saddr 172.20.0.0/16 ip daddr 172.20.0.0/16 icmp type echo-request accept' in rules()
# Emulate a pre-1.1.0 journal and firewall. Reconciliation must replace the
# firewall even though the link, fixed address and peers have not changed.
journal=Path('/run/agcm-links') / key
old=json.loads(journal.read_text())
del old['firewallVersion']
journal.write_text(json.dumps(old))
echo=next(line for line in rules().splitlines() if 'icmp type echo-request' in line)
call('nft','delete','rule','inet',table,'input','handle',echo.rsplit(' ',1)[1])
assert 'icmp type echo-request' not in rules()
before=ip('-j','addr','show','dev','agcm30')
apply(state)
assert 'ip saddr 172.20.0.0/16 ip daddr 172.20.0.0/16 icmp type echo-request accept' in rules()
assert ip('-j','addr','show','dev','agcm30')==before
assert 'iifname "agcm30" drop' in rules()
assert 'drop' in call('nft','list','chain','inet',table,'forward').stdout
assert not ip('route','show','default')
apply({})
assert 'agcm30' not in ip('link')
ip('link','add','agcm30','type','dummy')
assert apply(state,False).returncode!=0
apply({})
assert 'agcm30' in ip('link')
assert '192.0.2.12/24' in ip('addr','show','dev','eth0')
# An existing external child with no IPv4 address can receive a labelled
# AGCM fixed address without deleting the child or imposing an AGCM firewall.
ip('link','add','link','eth0','name','eth0.50','type','vlan','id','50')
ip('link','set','eth0.50','up')
key3='net_0000000000000003'
b3=dict(interface='eth0.50',address='172.22.1.11',parent='eth0',mode='attached')
external={key3:dict(cidr='172.22.0.0/16',vlan=50,links={'a':b3})}
apply(external)
apply(external)
assert '172.22.1.11/16' in ip('addr','show','dev','eth0.50')
assert 'eth0.50:agcm' in ip('addr','show','dev','eth0.50')
assert call('nft','list','table','inet','agcm_0000000000000003',ok=False).returncode!=0
apply({})
assert 'eth0.50' in ip('link')
assert '172.22.1.11/16' not in ip('addr','show','dev','eth0.50')
assert '192.0.2.12/24' in ip('addr','show','dev','eth0')
print('Managed VLAN lifecycle, mixed-tag parent, external VLAN address ownership and management preservation passed')

