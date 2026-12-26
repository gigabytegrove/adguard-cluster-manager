"""Only run in a disposable network namespace with --network none."""
import json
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
apply(state)
apply(state)
assert '172.20.1.11/16' in ip('addr','show','dev','agcm30')
assert 'agcm30' in call('nft','list','table','inet','agcm_0000000000000001').stdout
assert not ip('route','show','default')
apply({})
assert 'agcm30' not in ip('link')
ip('link','add','agcm30','type','dummy')
assert apply(state,False).returncode!=0
apply({})
assert 'agcm30' in ip('link')
assert '192.0.2.12/24' in ip('addr','show','dev','eth0')
print('Managed VLAN lifecycle, foreign link protection and management address preservation passed')
