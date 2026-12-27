"""Run only in a disposable Docker container with --network none.
Uses the Keepalived configurations exported by the real Go renderer.
A minimal DNS fixture serves the actual AGCM health helper over UDP and TCP.
No physical host NIC, production VLAN, or DNS node is touched.
"""
import ipaddress
import json
import os
from pathlib import Path
import socket
import socketserver
import struct
import subprocess
import sys
import threading
import time

ROOT = Path('/tmp/agcm-lab')
NODES = ['a', 'b', 'c']
VIPS = ['192.0.2.2','192.0.2.3','172.20.0.2','172.20.0.3']

def answer(data):
    # One standard A question; answer with the AGCM local-health fixture IP.
    pos = 12
    while pos < len(data) and data[pos]:
        pos += 1 + data[pos]
    end = pos + 5
    if len(data) < end:
        return b''
    return (data[:2] + struct.pack('!HHHHH', 0x8180, 1, 1, 0, 0) +
            data[12:end] + b'\xc0\x0c' + struct.pack('!HHIH',1,1,1,4) +
            socket.inet_aton('127.0.0.53'))

# Linux IP_PKTINFO preserves the destination address of a datagram received
# by a wildcard socket. Otherwise sendto() picks the fixed interface address
# rather than the floating VIP, and DNS clients discard the reply.
IP_PKTINFO = getattr(socket, 'IP_PKTINFO', 8)
PKTINFO = struct.Struct('=I4s4s')

class UDP(socketserver.BaseRequestHandler):
    def handle(self):
        data, sock, destination = self.request
        reply = answer(data)
        if reply:
            info = PKTINFO.pack(0, destination, b'\0'*4)
            sock.sendmsg([reply], [(socket.IPPROTO_IP, IP_PKTINFO, info)],
                         0, self.client_address)

class TCP(socketserver.StreamRequestHandler):
    def handle(self):
        size = self.rfile.read(2)
        if len(size) != 2:
            return
        reply = answer(self.rfile.read(struct.unpack('!H',size)[0]))
        if reply:
            self.wfile.write(struct.pack('!H',len(reply))+reply)

class UDPS(socketserver.ThreadingUDPServer):
    allow_reuse_address = True

    def server_bind(self):
        self.socket.setsockopt(socket.IPPROTO_IP, IP_PKTINFO, 1)
        super().server_bind()

    def get_request(self):
        data, ancillary, flags, client = self.socket.recvmsg(
            self.max_packet_size, socket.CMSG_SPACE(PKTINFO.size))
        if flags & (socket.MSG_TRUNC | socket.MSG_CTRUNC):
            raise OSError('truncated DNS datagram or packet metadata')
        for level, kind, value in ancillary:
            if level == socket.IPPROTO_IP and kind == IP_PKTINFO:
                _, _, destination = PKTINFO.unpack(value[:PKTINFO.size])
                return (data, self.socket, destination), client
        raise OSError('missing IPv4 destination metadata')
class TCPS(socketserver.ThreadingTCPServer):
    allow_reuse_address = True

if len(sys.argv)>1 and sys.argv[1]=='dns':
    with UDPS(('0.0.0.0',53),UDP) as udp, TCPS(('0.0.0.0',53),TCP) as tcp:
        threading.Thread(target=udp.serve_forever,daemon=True).start()
        tcp.serve_forever()
    sys.exit()

def run(*args, check=True):
    r=subprocess.run(args,text=True,capture_output=True,timeout=15)
    if check and r.returncode:
        raise RuntimeError(f'{args}: {r.stderr}\n{r.stdout}')
    return r.stdout
def ip(*args):
    return run('ip',*args)
def ns(n,*args):
    return run('ip','netns','exec',n,*args)
def start(n,*args):
    log=(ROOT/(n+'-'+Path(args[0]).name+'.log')).open('a')
    p=subprocess.Popen(['ip','netns','exec',n,*args],stdout=log,stderr=log)
    log.close()
    return p
def owners(address):
    result=[]
    for n in NODES:
        for link in json.loads(ns(n,'ip','-j','-4','addr','show')):
            if any(a['local']==address for a in link.get('addr_info',[])):
                assert link['ifname']==('agcm30' if address.startswith('172.') else 'ens18'), (address,n,link)
                result.append(n)
    return result
def wait_owners(expected=None,excluded=None):
    until=time.monotonic()+25
    last={}
    while time.monotonic()<until:
        last={v:owners(v) for v in VIPS}
        if all(len(x)==1 for x in last.values()) and (expected is None or all(last[k]==[v] for k,v in expected.items())) and (excluded is None or all(excluded not in last[k] for k in VIPS[2:])):
            time.sleep(2)
            stable={v:owners(v) for v in VIPS}
            if stable==last:
                return last
        time.sleep(.5)
    raise RuntimeError(f'VIP ownership did not converge: {last}')
def clients():
    for v in VIPS:
        client='smart' if v.startswith('172.') else 'lan'
        for transport in ['+notcp','+tcp']:
            deadline=time.monotonic()+8
            while True:
                r=run('ip','netns','exec',client,'dig',transport,'+short',
                      '+time=2','+tries=1','@'+v,'check.agcm-health.internal','A',check=False)
                if r.strip()=='127.0.0.53':
                    break
                if time.monotonic()>=deadline:
                    raise RuntimeError(f'DNS failed: {client} {v} {transport}: {r!r}')
                time.sleep(.3)


def cluster_dns():
    for node in NODES:
        for vip in VIPS:
            for transport in ("+notcp", "+tcp"):
                result = ns(
                    node, "dig", transport, "+short",
                    "+time=2", "+tries=1",
                    "@" + vip,
                    "check.agcm-health.internal", "A",
                )
                assert result.strip() == "127.0.0.53", (
                    node, vip, transport, result
                )

    print(
        "PASS: all three protected nodes resolve all four "
        "VIPs over UDP and TCP",
        flush=True,
    )

if os.getenv('AGCM_TEST')!='disposable':
    raise SystemExit('disposable test only')
assert {l['ifname'] for l in json.loads(ip('-j','link','show'))}=={'lo'}
assert not ip('netns','list').strip()
ROOT.mkdir(mode=0o700)
processes=[]
keep={}
dns={}
try:
    ip('link','add','trunk','type','bridge')
    ip('link','set','trunk','up')
    for i,n in enumerate(NODES+['lan','smart']):
        ip('netns','add',n)
        ip('link','add','p'+n,'type','veth','peer','name','q'+n)
        ip('link','set','p'+n,'master','trunk')
        ip('link','set','p'+n,'up')
        ip('link','set','q'+n,'netns',n)
        ns(n,'ip','link','set','q'+n,'name','ens18')
        ns(n,'ip','link','set','lo','up')
        ns(n,'ip','link','set','ens18','up')
        if n!='smart':
            ns(n,'ip','addr','add',f'192.0.2.{11+i}/24','dev','ens18')
        if n!='lan':
            ns(n,'ip','link','add','link','ens18','name','agcm30','type','vlan','id','30')
            ns(n,'ip','link','set','agcm30','up')
            ns(n,'ip','addr','add',f'172.20.1.{11+i}/16','dev','agcm30')
        assert not ns(n,'ip','route','show','default')

    # Install the actual managed firewall on every cluster
    # member. Journals must be isolated because network
    # namespaces otherwise share the container filesystem.
    key = "net_1234567890abcdef"
    links = {
        n: dict(
            interface="agcm30",
            address=f"172.20.1.{11+i}",
            parent="ens18",
            mode="static",
        )
        for i, n in enumerate(NODES)
    }

    for n in NODES:
        journal_dir = ROOT / n / "links"
        journal_dir.mkdir(parents=True, exist_ok=True)

        # The fixture initially creates the tagged link.
        # Remove it before handing ownership to AGCM.
        ns(n, "ip", "link", "delete", "agcm30")

        state = {
            key: dict(
                cidr="172.20.0.0/16",
                vlan=30,
                links=links,
            )
        }

        script = Path("/tmp/network.py").read_text()
        assert "/run/agcm-links" in script
        script = script.replace(
            "/run/agcm-links", str(journal_dir)
        )

        result = subprocess.run(
            [
                "ip", "netns", "exec", n,
                "python3", "-I", "-c", script, n,
            ],
            input=json.dumps(state),
            text=True,
            capture_output=True,
            timeout=30,
        )

        if result.returncode:
            raise RuntimeError(
                f"{n} firewall setup failed: "
                f"{result.stdout} {result.stderr}"
            )

        policy = ns(
            n, "nft", "list", "table", "inet",
            "agcm_1234567890abcdef"
        )

        for protocol in ("udp", "tcp"):
            assert (
                f"ct state established {protocol} sport 53"
                in policy
            ), (n, protocol, policy)

        assert 'iifname "agcm30" drop' in policy
        assert 'oifname "agcm30" drop' in policy

        print(
            f"PASS: actual AGCM managed firewall on {n}",
            flush=True,
        )

    for n in NODES:
        work=ROOT/n
        (work/'vrrp').mkdir(parents=True)
        for f in ['maintenance']+['yield_vip_lab'+str(i) for i in range(4)]:
            (work/'vrrp'/f).write_text('0\n')
        config=Path('/fixtures')/(n+'.conf')
        dns[n]=start(n,sys.executable,__file__,'dns')
        processes.append(dns[n])
        ns(n,'keepalived','--config-test','--use-file='+str(config))
        # Separate PID files, while each process has its own network namespace.
        keep[n]=start(n,'keepalived','--dont-fork','--vrrp','--log-console','--use-file='+str(config),'--pid='+str(work/'keepalived.pid'),'--vrrp_pid='+str(work/'vrrp.pid'))
        processes.append(keep[n])
    first=wait_owners({v:("a" if i%2==0 else "b") for i,v in enumerate(VIPS)})
    print('Initial VIP ownership:',first,flush=True)
    clients()
    cluster_dns()
    print('PASS: four independent VIPs, actual Keepalived, UDP and TCP DNS',first,flush=True)
    assert not ns('smart','ip','route','show','default')
    assert not ns('lan','ip','route','show','default')
    # All service connectivity disappears from one owner; management VIPs
    # must stay where they were and both tagged VIPs remain reachable.
    victim=first['172.20.0.2'][0]
    ns(victim,'ip','link','set','agcm30','down')
    after=wait_owners({v:first[v][0] for v in VIPS[:2]},excluded=victim)
    assert after['172.20.0.2']!=[victim],after
    clients()
    print('PASS: VLAN failure did not move management VIPs',after,flush=True)
    ns(victim,'ip','link','set','agcm30','up')
    wait_owners({v:first[v][0] for v in VIPS})
    cluster_dns()
    # DNS process failure on one owner must transfer its VIPs.
    victim=after['192.0.2.2'][0]
    dns[victim].terminate()
    dns[victim].wait(timeout=5)
    deadline=time.monotonic()+25
    while time.monotonic()<deadline:
        last={v:owners(v) for v in VIPS}
        if all(len(x)==1 and victim not in x for x in last.values()):
            break
        time.sleep(.5)
    else:
        raise RuntimeError(f'DNS failover did not converge: {last}')
    clients()
    cluster_dns()
    print('PASS: DNS failure transferred service addresses',last,flush=True)
finally:
    for p in processes:
        if p.poll() is None:
            p.terminate()
    for p in processes:
        try:p.wait(timeout=4)
        except subprocess.TimeoutExpired:p.kill()
    for n in NODES+['lan','smart']:
        run('ip','netns','delete',n,check=False)
    for f in sorted(ROOT.glob('*.log')):
        print(f'=== {f.name} ===\n'+f.read_text()[-7000:])
