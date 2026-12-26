"""Controller for AGCM-owned Linux VLANs. Receives replicated state on stdin."""
import ipaddress as ip
import json
import os
import pathlib
import re
import subprocess
import sys

root = pathlib.Path('/run/agcm-links')
root.mkdir(mode=0o700, exist_ok=True)
node = sys.argv[1]
desired = json.load(sys.stdin)
if os.getenv('AGCM_NETWORK')=='host':
    sys.exit('host mode requires existing interfaces')
errors = []

def run(*argv, data=None, check=True):
    return subprocess.run(argv, input=data, text=True, stdout=subprocess.PIPE,
                          check=check, timeout=12).stdout

def owned(dev, key):
    alias = pathlib.Path('/sys/class/net') / dev / 'ifalias'
    return alias.is_file() and alias.read_text().strip() == 'agcm:' + key

def clean(path):
    key = path.name
    dev = json.loads(path.read_text())['dev']
    if not re.fullmatch(r'agcm[0-9]{1,4}', dev):
        raise ValueError('invalid journal')
    if not owned(dev, key) and pathlib.Path('/sys/class/net', dev).exists():
        raise ValueError('refusing to modify foreign link ' + dev)
    if (root / (key+'.lease')).exists():
        run('systemctl','stop','agcm-lease-'+key,check=False)
        (root / (key+'.lease')).unlink()
    if owned(dev,key):
        run('ip','link','delete',dev)
    table = 'agcm_'+key[4:]
    run('nft','delete','table','inet',table,check=False)
    path.unlink()

def config(n):
    b=n['links'][node]
    return dict(dev=b['interface'], link=b, cidr=n['cidr'], tag=n['vlan'],
                peers=sorted(x['address'] for x in n['links'].values()))

def ensure(key,c):
    b=c['link']
    dev,tag,parent=c['dev'],c['tag'],b['parent']
    if not 1<=tag<=4094 or dev!='agcm'+str(tag) or not re.fullmatch('[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}',parent):
        raise ValueError('invalid VLAN')
    network=ip.IPv4Network(c['cidr'])
    addr=str(ip.IPv4Address(b['address']))
    prefix=f'{addr}/{network.prefixlen}'
    peers=', '.join(str(ip.IPv4Address(x)) for x in c['peers'])
    path=root/key
    table='agcm_'+key[4:]
    if os.getenv('AGCM_NETWORK')=='host' or (b['mode']=='dhcp' and os.getenv('AGCM_CONTAINER')):
        raise ValueError('host mode requires an existing link')
    if not path.exists():
        if pathlib.Path('/sys/class/net',dev).exists():
            raise ValueError('interface already exists, use existing mode')
        links=json.loads(run('ip','-j','-d','link','show'))
        for link in links:
            info=link.get('linkinfo',{})
            if link.get('link')==parent and info.get('info_kind')=='vlan' and info.get('info_data',{}).get('id')==tag:
                raise ValueError('parent already carries this VLAN')
        for link in json.loads(run('ip','-j','-4','addr','show')):
            for a in link.get('addr_info',[]):
                if network.overlaps(ip.IPv4Interface(str(a['local'])+'/'+str(a['prefixlen'])).network):
                    raise ValueError('overlaps a local subnet')
        if run('nft','list','table','inet',table,check=False):
            raise ValueError('existing firewall table')
        tmp=root/(key+'.tmp')
        tmp.write_text(json.dumps(c))
        tmp.replace(path)
    if not owned(dev,key):
        run('ip','link','add','link',parent,'name',dev,'type','vlan','id',str(tag))
        run('ip','link','set',dev,'alias','agcm:'+key)
    if not run('nft','list','table','inet',table,check=False):
        run('nft','-f','-',data=f"""table inet {table} {{
chain input {{
 type filter hook input priority -10; policy accept;
 iifname "{dev}" udp sport 67 udp dport 68 accept
 iifname "{dev}" ip saddr {{ {peers} }} ip protocol 112 ip ttl 255 accept
 iifname "{dev}" ip saddr {network} ip daddr {network} udp dport 53 accept
 iifname "{dev}" ip saddr {network} ip daddr {network} tcp dport 53 accept
 iifname "{dev}" drop
}}
chain forward {{
 type filter hook forward priority -10; policy accept;
 iifname "{dev}" drop
 oifname "{dev}" drop
}}
}}"""+'\n')
    run('ip','link','set',dev,'up')
    if b['mode']=='static':
        if not any(a['local']==addr for l in json.loads(run('ip','-j','-4','addr','show','dev',dev)) for a in l['addr_info']):
            run('arping','-D','-c','2','-w','3','-I',dev,addr)
            run('ip','addr','add',prefix,'dev',dev)
    elif b['mode']=='dhcp':
        if os.getenv('AGCM_CONTAINER'):
            raise ValueError('use an attached DHCP link in existing mode in Docker')
        unit='agcm-lease-'+key
        if run('systemctl','is-active',unit,check=False).strip()!='active':
            hook=root/(key+'.lease')
            hook.write_text(f"""#!/bin/sh
set -eu
case "$1" in
bound|renew)
 if [ "$ip" != "{addr}" ] || [ "$subnet" != "{network.netmask}" ]; then
  ip addr del {prefix} dev {dev} 2>/dev/null || true
  exit 1
 fi
 ip addr replace {prefix} dev {dev}
 ;;
deconfig|nak) ip addr del {prefix} dev {dev} 2>/dev/null || true ;;
esac
""")
            hook.chmod(0o700)
            run('systemd-run','--collect','--unit='+unit,'/usr/bin/busybox','udhcpc','-f','-a','-i',dev,'-s',str(hook))

for path in root.glob('net_*'):
    if not re.fullmatch('net_[0-9a-f]{16}',path.name):
        continue
    try:
        if path.name not in desired or json.loads(path.read_text())!=config(desired[path.name]):
            clean(path)
    except Exception as e:
        errors.append(str(e))
for key,n in desired.items():
    try:
        if not re.fullmatch('net_[0-9a-f]{16}',key):
            raise ValueError('invalid network identifier')
        if (root/key).exists() and json.loads((root/key).read_text())!=config(n):
            raise ValueError('previous network still active')
        ensure(key,config(n))
    except Exception as e:
        errors.append(key+' '+str(e))
if errors:
    sys.exit('\n'.join(errors))
