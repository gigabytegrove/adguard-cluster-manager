#!/usr/bin/python3 -I
from pathlib import Path
import subprocess
import os
import sys
from ipaddress import IPv4Address,IPv4Interface

ready=Path('/run/agcm-bound')
identity=Path('/state/lan-ip')
event=sys.argv[1]
if event in ('deconfig','nak'):
    ready.unlink(missing_ok=True)
elif event in ('renew','bound'):
    addr=IPv4Interface(os.environ['ip']+'/'+os.environ['subnet'])
    if identity.exists() and identity.read_text()!=str(addr.ip):
        ready.unlink(missing_ok=True)
        sys.exit('DHCP identity changed. Verify reservation before rejoining.')
    subprocess.run(['ip','address','replace',str(addr),'dev','lan0'],check=True)
    if os.getenv('router'):
        gw=IPv4Address(os.environ['router'].split()[0])
        if gw not in addr.network:
            sys.exit('invalid DHCP router')
        subprocess.run(['ip','route','replace','default','via',str(gw),'dev','lan0'],check=True)
    if os.getenv('dns'):
        Path('/etc/resolv.conf').write_text(''.join('nameserver '+str(IPv4Address(x))+'\n' for x in os.environ['dns'].split()))
    identity.write_text(str(addr.ip))
    ready.touch()
