"""Controller for AGCM-owned Linux VLANs. Receives replicated state on stdin."""
import ipaddress as ip
import json
import os
import pathlib
import re
import subprocess
import shutil
import sys

root = pathlib.Path('/run/agcm-links')
root.mkdir(mode=0o700, exist_ok=True)
node = sys.argv[1]
desired = json.load(sys.stdin)
errors = {}

def run(*argv, data=None, check=True):
    return subprocess.run(argv, input=data, text=True, stdout=subprocess.PIPE,
                          check=check, timeout=12).stdout

def owned(dev, key):
    alias = pathlib.Path('/sys/class/net') / dev / 'ifalias'
    return alias.is_file() and alias.read_text().strip() == 'agcm:' + key

def clean(path):
    key = path.name
    c = json.loads(path.read_text())
    dev = c['dev']
    if c['link']['mode']=='attached':
        # Existing VLANs are never deleted, brought down or renamed. A label
        # identifies just the address added by this controller.
        if not re.fullmatch(r'[A-Za-z0-9_][A-Za-z0-9_.-]{0,9}',dev):
            raise ValueError('invalid attached interface journal')
        if pathlib.Path('/sys/class/net',dev).exists():
            if not any(l['ifname']==dev for l in vlan_children(c['link']['parent'],c['tag'])):
                raise ValueError(f'{dev} no longer matches the recorded VLAN; refusing to remove an address')
            current = addresses(dev)
            for a in current:
                if a['local']==c['link']['address'] and a.get('label')==dev+':agcm':
                    prefix=ip.IPv4Interface(f"{a['local']}/{a['prefixlen']}").network
                    if any(other['local']!=a['local'] and ip.IPv4Address(other['local']) in prefix for other in current):
                        raise ValueError(f'{dev} now has other addresses in {prefix}; refusing to remove a possibly primary address')
                    run('ip','addr','del',f"{a['local']}/{a['prefixlen']}",'dev',dev)
        path.unlink()
        return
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

def addresses(dev):
    return [a for l in json.loads(run('ip','-j','-4','addr','show','dev',dev)) for a in l.get('addr_info',[])]

def vlan_children(parent,tag):
    links=json.loads(run('ip','-j','-d','link','show'))
    parent_index=next((l['ifindex'] for l in links if l['ifname']==parent),None)
    if parent_index is None:
        raise ValueError(f'VLAN parent {parent} does not exist')
    return [l for l in links if
            (l.get('link')==parent or l.get('link_index')==parent_index)
            and l.get('linkinfo',{}).get('info_kind')=='vlan'
            and l.get('linkinfo',{}).get('info_data',{}).get('id')==tag]

def config(n):
    b=n['links'][node]
    return dict(dev=b['interface'], link=b, cidr=n['cidr'], tag=n['vlan'],
                peers=sorted(x['address'] for x in n['links'].values()),
                firewallVersion=3)

def ensure(key,c):
    b=c['link']
    dev,tag,parent=c['dev'],c['tag'],b['parent']
    attached=b['mode']=='attached'
    valid_dev = re.fullmatch(r'[A-Za-z0-9_][A-Za-z0-9_.-]{0,9}',dev) if attached else dev=='agcm'+str(tag)
    if not 1<=tag<=4094 or not valid_dev or not re.fullmatch('[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}',parent):
        raise ValueError('invalid VLAN')
    network=ip.IPv4Network(c['cidr'])
    addr=str(ip.IPv4Address(b['address']))
    prefix=f'{addr}/{network.prefixlen}'
    peers=', '.join(str(ip.IPv4Address(x)) for x in c['peers'])
    path=root/key
    table='agcm_'+key[4:]
    if os.getenv('AGCM_NETWORK')=='host' or (b['mode']=='dhcp' and os.getenv('AGCM_CONTAINER')):
        raise ValueError('host mode requires an existing link')
    previous = json.loads(path.read_text()) if path.exists() else None
    children=vlan_children(parent,tag)
    if attached:
        matching=next((l for l in children if l['ifname']==dev),None)
        if not matching or 'UP' not in matching.get('flags',[]):
            raise ValueError(f'{dev} must be an up VLAN {tag} child of {parent}; AGCM does not change external link state')
        if owned(dev,key) or str(matching.get('ifalias','')).startswith('agcm:'):
            raise ValueError('select managed mode for an AGCM-owned VLAN')
    if not path.exists():
        if not attached and children:
            names=', '.join(l['ifname'] for l in children)
            raise ValueError(f'{parent} already has VLAN {tag} on {names}. Reuse that child, or choose Assign address to existing VLAN; other tags and untagged traffic on {parent} remain supported')
        if not attached and pathlib.Path('/sys/class/net',dev).exists():
            raise ValueError(f'{dev} already exists; AGCM will not replace a foreign interface')
        if attached and any(a['local']==addr for a in addresses(dev)):
            raise ValueError(f'{addr} already exists on {dev}; choose Existing interface to retain external ownership')
        for link in json.loads(run('ip','-j','-4','addr','show')):
            for a in link.get('addr_info',[]):
                if network.overlaps(ip.IPv4Interface(str(a['local'])+'/'+str(a['prefixlen'])).network):
                    raise ValueError(f'{network} overlaps {a["local"]}/{a["prefixlen"]} on {link["ifname"]}. Tagged and untagged traffic can share {parent}, but overlapping connected IP networks in one routing table cannot safely be provisioned. Use the existing address or correct the prefix')
        if not attached and run('nft','list','table','inet',table,check=False):
            raise ValueError('existing firewall table')
        tmp=root/(key+'.tmp')
        tmp.write_text(json.dumps(c))
        tmp.replace(path)
    if not attached and not owned(dev,key):
        if pathlib.Path('/sys/class/net',dev).exists():
            raise ValueError('refusing to modify foreign link '+dev)
        run('ip','link','add','link',parent,'name',dev,'type','vlan','id',str(tag))
        run('ip','link','set',dev,'alias','agcm:'+key)
    # On peer-set edits, replace only this firewall table atomically; the
    # physical link and its service address remain up.
    have_table = not attached and bool(run('nft','list','table','inet',table,check=False))
    if not attached and (not have_table or previous != c):
        replace = f'delete table inet {table}\n' if have_table else ''
        run('nft','-f','-',data=replace+f"""table inet {table} {{
chain input {{
 type filter hook input priority -10; policy accept;
 iifname "{dev}" udp sport 67 udp dport 68 accept
 iifname "{dev}" ip saddr {{ {peers} }} ip protocol 112 ip ttl 255 accept
 iifname "{dev}" ip saddr {network} ip daddr {network} udp dport 53 accept
 iifname "{dev}" ip saddr {network} ip daddr {network} tcp dport 53 accept
 iifname "{dev}" ip saddr {network} ip daddr {network} ct state established udp sport 53 accept
 iifname "{dev}" ip saddr {network} ip daddr {network} ct state established tcp sport 53 accept
 iifname "{dev}" ip saddr {network} ip daddr {network} icmp type echo-request accept
 iifname "{dev}" drop
}}
chain forward {{
 type filter hook forward priority -10; policy accept;
 iifname "{dev}" drop
 oifname "{dev}" drop
}}
}}"""+'\n')
    tmp=root/(key+'.tmp')
    tmp.write_text(json.dumps(c))
    tmp.replace(path)
    if not attached:
        run('ip','link','set',dev,'up')
    if b['mode'] in ('static','attached'):
        current = addresses(dev)
        if any(a['local']==addr and a['prefixlen']!=network.prefixlen for a in current):
            raise ValueError('service address has an incorrect prefix')
        if attached and any(a['local']==addr and a.get('label')!=dev+':agcm' for a in current):
            raise ValueError(f'{addr} on {dev} is not AGCM-owned; select Existing interface')
        if not any(a['local']==addr for a in current):
            run('arping','-D','-c','2','-w','3','-I',dev,addr)
            args=['ip','addr','add',prefix,'dev',dev]
            if attached:
                args+=['label',dev+':agcm']
            run(*args)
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
            run('systemd-run','--collect','--unit='+unit,shutil.which('busybox') or '/usr/bin/busybox','udhcpc','-f','-a','-i',dev,'-s',str(hook))

for path in root.glob('net_*'):
    if not re.fullmatch('net_[0-9a-f]{16}',path.name):
        continue
    try:
        if path.name not in desired:
            clean(path)
        else:
            old, new = json.loads(path.read_text()), config(desired[path.name])
            if any(old[k]!=new[k] for k in ('dev','link','cidr','tag')):
                clean(path)
    except Exception as e:
        errors[path.name]=str(e)
for key,n in desired.items():
    try:
        if not re.fullmatch('net_[0-9a-f]{16}',key):
            raise ValueError('invalid network identifier')
        if key in errors:
            continue
        ensure(key,config(n))
    except Exception as e:
        errors[key]=str(e)
if errors:
    print(json.dumps(errors))
    sys.exit(1)

