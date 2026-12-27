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

# AGCM 1.1.1: verify DNS reply handling and migration.
policy = rules()

for protocol in ("udp", "tcp"):
    reply = (
        'iifname "agcm30" '
        'ip saddr 172.20.0.0/16 '
        'ip daddr 172.20.0.0/16 '
        f'ct state established {protocol} sport 53 accept'
    )
    assert reply in policy, reply
    assert policy.index(reply) < policy.index(
        'iifname "agcm30" drop'
    )

# Create an isolated peer on the existing VLAN trunk.
# Both endpoints remain inside the disposable container.
import socket
import time

peer_ns = "agcm-dns-peer"

peer_program = r"""
import socket
import select

address = "172.20.1.12"

udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
udp.bind((address, 53))

tcp = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
tcp.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
tcp.bind((address, 53))
tcp.listen(8)

management = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
management.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
management.bind((address, 8444))
management.listen(8)

def receive_exact(conn, length):
    result = b""
    while len(result) < length:
        chunk = conn.recv(length - len(result))
        if not chunk:
            raise EOFError("Incomplete DNS message")
        result += chunk
    return result

def response(query):
    if len(query) < 12:
        raise ValueError("Invalid DNS message")
    # Return a valid empty DNS response with the original
    # transaction ID and question.
    return (
        query[:2] + bytes.fromhex("81800001000000000000")
        + query[12:]
    )

print("READY", flush=True)

while True:
    readable, _, _ = select.select(
        [udp, tcp, management], [], []
    )

    for listener in readable:
        if listener is udp:
            query, sender = udp.recvfrom(4096)
            udp.sendto(response(query), sender)
        elif listener is tcp:
            conn, _ = tcp.accept()
            with conn:
                conn.settimeout(2)
                try:
                    length = int.from_bytes(
                        receive_exact(conn, 2), "big"
                    )
                    query = receive_exact(conn, length)
                    reply = response(query)
                    conn.sendall(
                        len(reply).to_bytes(2, "big") + reply
                    )
                except (OSError, EOFError, ValueError):
                    pass
        else:
            conn, _ = management.accept()
            conn.close()
"""

query = bytes.fromhex(
    "123401000001000000000000"
    "076578616d706c6503636f6d00"
    "00010001"
)

def read_exact(conn, length):
    result = b""
    while len(result) < length:
        chunk = conn.recv(length - len(result))
        if not chunk:
            raise EOFError("Incomplete DNS response")
        result += chunk
    return result

def dns_probe(protocol):
    kind = (
        socket.SOCK_DGRAM
        if protocol == "udp"
        else socket.SOCK_STREAM
    )

    with socket.socket(socket.AF_INET, kind) as conn:
        conn.settimeout(1.5)
        conn.bind(("172.20.1.11", 0))
        conn.connect(("172.20.1.12", 53))

        if protocol == "udp":
            conn.send(query)
            reply = conn.recv(4096)
        else:
            conn.sendall(
                len(query).to_bytes(2, "big") + query
            )
            length = int.from_bytes(
                read_exact(conn, 2), "big"
            )
            reply = read_exact(conn, length)

        assert reply[:2] == query[:2]
        assert reply[2:4] == bytes.fromhex("8180")
        assert reply[12:] == query[12:]

def expect_timeout(protocol):
    try:
        dns_probe(protocol)
    except socket.timeout:
        print(f"Legacy {protocol.upper()} failure reproduced")
    else:
        raise AssertionError(
            f"Legacy {protocol.upper()} unexpectedly passed"
        )

def assert_dns_passes():
    for protocol in ("udp", "tcp"):
        dns_probe(protocol)
        print(f"Cross-node {protocol.upper()} DNS: PASS")

def assert_unsolicited_udp_blocked():
    with socket.socket(
        socket.AF_INET, socket.SOCK_DGRAM
    ) as listener:
        listener.bind(("172.20.1.11", 0))
        listener.settimeout(1.0)
        port = listener.getsockname()[1]

        call(
            "ip", "netns", "exec", peer_ns,
            "python3", "-c",
            "import socket,sys;"
            "s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);"
            "s.bind(('172.20.1.12',53));"
            "s.sendto(b'unsolicited',"
            "('172.20.1.11',int(sys.argv[1])))",
            str(port),
        )

        try:
            listener.recvfrom(4096)
        except socket.timeout:
            print("Unsolicited UDP DNS reply: BLOCKED")
        else:
            raise AssertionError(
                "Unsolicited UDP DNS reply accepted"
            )

def assert_management_blocked():
    with socket.socket(
        socket.AF_INET, socket.SOCK_STREAM
    ) as listener:
        listener.bind(("172.20.1.11", 8444))
        listener.listen(1)

        result = call(
            "ip", "netns", "exec", peer_ns,
            "python3", "-c",
            "import socket;"
            "s=socket.socket();"
            "s.settimeout(1);"
            "s.connect(('172.20.1.11',8444))",
            ok=False,
        )

        assert result.returncode != 0
        assert "TimeoutError" in result.stderr, result.stderr
        print("Inbound management TCP 8444: BLOCKED")

server = None

try:
    ip("netns", "add", peer_ns)
    ip("link", "set", "other", "netns", peer_ns)

    def peer_ip(*args):
        return call("ip", "-n", peer_ns, *args).stdout

    peer_ip("link", "set", "lo", "up")
    peer_ip("link", "set", "other", "up")
    peer_ip(
        "link", "add", "link", "other",
        "name", "peer30", "type", "vlan", "id", "30"
    )
    peer_ip("link", "set", "peer30", "up")
    peer_ip(
        "addr", "add", "172.20.1.12/16",
        "dev", "peer30"
    )

    server = subprocess.Popen(
        [
            "ip", "netns", "exec", peer_ns,
            "python3", "-u", "-c", peer_program,
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )

    import select

    ready, _, _ = select.select([server.stdout], [], [], 5)
    assert ready, "DNS peer did not start"
    assert server.stdout.readline().strip() == "READY"

    # Establish the corrected policy works.
    assert_dns_passes()

    # Reproduce the exact 1.1.0 firewall defect.
    previous_journal = json.loads(journal.read_text())
    assert previous_journal["firewallVersion"] == 3

    legacy_journal = dict(previous_journal)
    legacy_journal["firewallVersion"] = 2
    journal.write_text(json.dumps(legacy_journal))

    for protocol in ("udp", "tcp"):
        line = next(
            line for line in rules().splitlines()
            if f"ct state established {protocol} sport 53"
            in line
        )
        call(
            "nft", "delete", "rule", "inet",
            table, "input", "handle",
            line.rsplit(" ", 1)[1]
        )

    for protocol in ("udp", "tcp"):
        expect_timeout(protocol)

    # Reconciliation must repair an existing installation.
    address_before = ip(
        "-j", "addr", "show", "dev", "agcm30"
    )

    apply(state)

    assert json.loads(
        journal.read_text()
    )["firewallVersion"] == 3

    assert ip(
        "-j", "addr", "show", "dev", "agcm30"
    ) == address_before

    assert_dns_passes()
    assert_management_blocked()

    # Repeated reconciliation must preserve functionality.
    apply(state)
    assert_dns_passes()

    # Stop the peer DNS listener so a fresh socket can send
    # unsolicited traffic from source port 53.
    server.terminate()
    server.wait(timeout=5)
    server = None

    assert_unsolicited_udp_blocked()

    assert 'iifname "agcm30" drop' in rules()

    print(
        "DNS reply regression, legacy failure reproduction, "
        "policy migration and management isolation: PASS"
    )

finally:
    if server is not None:
        server.terminate()
        try:
            server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            server.kill()
            server.wait()

    # Return the veth peer to the original namespace before
    # continuing the existing VLAN lifecycle tests.
    call(
        "ip", "-n", peer_ns, "link", "delete", "peer30",
        ok=False
    )
    call(
        "ip", "-n", peer_ns, "link", "set",
        "other", "netns", str(os.getpid()),
        ok=False
    )
    call("ip", "netns", "delete", peer_ns, ok=False)

    if "other" in ip("link"):
        ip("link", "set", "other", "up")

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

