#!/usr/bin/python3 -I
import fcntl
import json
import os
from pathlib import Path
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import time

slug='adguard-cluster-manager'
services={slug+'-resolver':'unbound','AdGuardHome':'AdGuardHome',slug+'-vrrp':'keepalived',slug:slug}
sock='/run/agcm-control'
units=Path('/etc/systemd/system')
state=Path('/state')
running={}
wanted=set()
retry={}
done=False

def unit(n):
    return units/(n+'.service')

def start(n):
    if n in running and running[n].poll() is None:
        return
    if n==slug:
        cmd=['/usr/bin/'+slug,'run']
    else:
        line=next(x for x in unit(n).read_text().splitlines() if x.startswith('ExecStart='))
        cmd=shlex.split(line.split('=',1)[1])
        if cmd[0] not in ['/usr/sbin/'+services[n],'/usr/bin/'+services[n],'/opt/AdGuardHome/AdGuardHome']:
            raise ValueError('unexpected service executable')
    running[n]=subprocess.Popen(cmd)
    wanted.add(n)
    retry[n]=time.monotonic()+4

def stop(n):
    wanted.discard(n)
    child=running.pop(n,None)
    if child and child.poll() is None:
        child.terminate()
        try:
            child.wait(8)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()

def control(action,name='',*args):
    n=name.removesuffix('.service')
    if action=='daemon-reload':
        return ''
    if n not in services:
        if action=='show':
            return 'LoadState=not-found\nActiveState=inactive'
        raise ValueError('unmanaged unit')
    flag=state/(n+'.enabled')
    active=n in running and running[n].poll() is None
    if action=='show':
        return 'LoadState='+('loaded' if unit(n).exists() or n==slug else 'not-found')+'\nActiveState='+('active\nSubState=running' if active else 'inactive\nSubState=dead')
    if n==slug:
        raise ValueError('recreate the manager container to change its lifecycle')
    if action=='enable':
        flag.touch()
    elif action=='disable':
        flag.unlink(missing_ok=True)
    elif action=='reload':
        if not active:
            raise ValueError('unit inactive')
        running[n].send_signal(signal.SIGHUP)
    elif action in ('start','stop','restart'):
        if action!='start':
            stop(n)
        if action!='stop':
            start(n)
    else:
        raise ValueError('unsupported action')
    return ''

def finish(*args):
    global done
    done=True

def run():
    mode=os.getenv('AGCM_NETWORK','')
    if mode not in ('macvlan','ipvlan','host'):
        sys.exit('choose macvlan, ipvlan or host')
    os.umask(0o077)
    state.mkdir(exist_ok=True)
    lock=(state/'lock').open('a')
    fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
    for d in ('/run/'+slug,'/run/'+slug+'-vrrp','/run/systemd/system'):
        Path(d).mkdir(parents=True,exist_ok=True)
    for d in ('/etc/'+slug,'/var/lib/'+slug,'/var/log/'+slug,'/opt/AdGuardHome','/etc/systemd/system'):
        dest=state/d[1:]
        dest.mkdir(parents=True,exist_ok=True)
        p=Path(d)
        if p.is_symlink() and p.readlink()==dest:
            continue
        if p==units and p.exists() and not p.is_symlink():
            vendor = Path('/etc/systemd/vendor-units')
            shutil.copytree(
                p,
                vendor,
                symlinks=True,
                dirs_exist_ok=True,
            )
            shutil.rmtree(p)
        if p.exists():
            p.rmdir()
        p.symlink_to(dest)
    signal.signal(signal.SIGINT,finish)
    signal.signal(signal.SIGTERM,finish)
    Path(sock).unlink(missing_ok=True)
    server=socket.socket(socket.AF_UNIX)
    server.bind(sock)
    server.listen(32)
    server.settimeout(.4)
    lease=None
    ready=Path('/run/agcm-bound')
    ready.unlink(missing_ok=True)
    if os.getenv('AGCM_DHCP')=='1':
        if mode!='macvlan':
            sys.exit('LAN DHCP requires macvlan')
        for i in range(60):
            if Path('/sys/class/net/lan0').exists():
                break
            time.sleep(.5)
        subprocess.run(['ip','link','set','lan0','up'],check=True)
        lease=subprocess.Popen(['busybox','udhcpc','-f','-a','-i','lan0','-s','/usr/local/bin/agcm-lease'])
        for i in range(120):
            if ready.exists() or done:
                break
            time.sleep(.5)
        if not ready.exists():
            sys.exit('no LAN DHCP lease, check reservation or previous identity')
    elif mode!='host':
        links=json.loads(subprocess.check_output(['ip','-j','-d','link','show']))
        if not any(l.get('linkinfo',{}).get('info_kind')==mode for l in links):
            sys.exit('expected a Docker '+mode+' attachment')
    try:
        for n in services:
            if n==slug or (state/(n+'.enabled')).exists():
                start(n)
        while not done:
            if lease and (lease.poll() is not None or not ready.exists()):
                sys.exit('lease lost, stopping services')
            for n in list(wanted):
                if running[n].poll() is not None and time.monotonic()>=retry[n]:
                    start(n)
            try:
                conn,_=server.accept()
            except socket.timeout:
                continue
            with conn:
                conn.settimeout(3)
                try:
                    req=json.loads(conn.makefile('rb').readline(4096))
                    result=[0,control(*req)]
                except Exception as e:
                    result=[1,str(e)]
                try:
                    conn.sendall(json.dumps(result).encode())
                except OSError:
                    pass
    finally:
        for n in (slug+'-vrrp',slug,'AdGuardHome',slug+'-resolver'):
            stop(n)
        if lease:
            lease.terminate()

def client(args):
    with socket.socket(socket.AF_UNIX) as s:
        s.settimeout(15)
        s.connect(sock)
        s.sendall(json.dumps(args).encode()+b'\n')
        rc,out=json.loads(s.makefile('rb').read())
        if rc:
            sys.exit(out)
        return out

if __name__=='__main__':
    if sys.argv[1]=='run':
        run()
    elif sys.argv[1]=='health':
        if 'ActiveState=active' not in client(['show',slug]):
            sys.exit(1)
        with socket.create_connection(('127.0.0.1',int(os.getenv('AGCM_WEB_PORT','8443'))),3):
            pass
        for name in services:
            if (state/(name+'.enabled')).exists() and 'ActiveState=active' not in client(['show',name]):
                sys.exit(1)
    else:
        print(client(sys.argv[1:]))
