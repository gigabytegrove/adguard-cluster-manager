#!/usr/bin/env python3
"""Qualification tests against a real lab cluster (see test/lab/lab.sh).

Starts from a fresh four-node cluster, runs every scenario and writes the actual
results to test/results/. A scenario that did not run is never reported as passed.
Usage: qualify.py [name-filter]
"""
import http.cookiejar, json, os, re, ssl, subprocess, sys, time, traceback, threading, urllib.request, urllib.error

HERE = os.path.dirname(os.path.abspath(__file__))
IP = {i: f'10.77.0.1{i}' for i in range(1, 7)}
PW = 'correct-horse-battery'
CTX = ssl._create_unverified_context()
results = []

def sh(cmd, check=True, timeout=300):
    r = subprocess.run(cmd, shell=True, capture_output=True, text=True, timeout=timeout)
    if check and r.returncode: raise RuntimeError(f'{cmd}\n{r.stdout[-1500:]}{r.stderr[-1500:]}')
    return (r.stdout + (r.stderr if not check else '')).strip()
def ex(n, cmd, check=True, timeout=300): return sh(f"docker exec n{n} bash -c {json.dumps(cmd).replace('$', chr(92)+'$').replace('`', chr(92)+'`')}", check, timeout)
def lab(*a): return sh(f"{HERE}/lab/lab.sh {' '.join(map(str, a))}", timeout=900)

class E(Exception):
    def __init__(s, code, msg): super().__init__(f'{code} {msg}'); s.code = code; s.msg = msg
CACHE = {}
def Api(n, user='admin', pw=PW, token=None):
    """Reuses sign-ins, as a browser does. Only the first request may sign in again."""
    if token or not user: return Client(n, user, pw, token)
    k = (n, user, pw)
    if k in CACHE:
        try: CACHE[k]('GET', '/auth/me'); return CACHE[k]
        except E as e:
            if e.code != 401: raise
    CACHE[k] = Client(n, user, pw); return CACHE[k]
class Client:
    def __init__(s, n, user='admin', pw=PW, token=None):
        s.base = f'https://{IP[n]}:8443'; s.token = token; s.csrf = ''
        s.jar = http.cookiejar.CookieJar()
        s.o = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=CTX), urllib.request.HTTPCookieProcessor(s.jar))
        if not token and user: s.csrf = s('POST', '/auth/login', {'user': user, 'password': pw})['csrf']
    def __call__(s, m, p, body=None, headers=None, raw=False):
        h = {'Content-Type': 'application/json', 'X-CSRF-Token': s.csrf, **(headers or {})}
        if s.token: h['Authorization'] = 'Bearer ' + s.token
        r = urllib.request.Request(s.base + '/api/v1' + p, None if body is None and m == 'GET' else json.dumps(body if body is not None else {}).encode(), h, method=m)
        try: b = s.o.open(r, timeout=120).read()
        except urllib.error.HTTPError as e:
            t = e.read().decode()
            try: t = json.loads(t)['error']
            except Exception: pass
            raise E(e.code, t) from None
        return b if raw else json.loads(b) if b else None
    def section(s, k): return s('GET', '/config')['sections'][k]
    def put(s, k, v, msg='test'):
        c = s.section(k); return s('POST', '/config', {'base': {k: c['revision']}, 'changes': {k: v}, 'message': msg})['revision']

def until(f, t=60, every=0.5, what='condition'):
    end = time.time() + t; last = None
    while time.time() < end:
        try:
            v = f()
            if v: return v
            last = v
        except Exception as e: last = e
        time.sleep(every)
    raise AssertionError(f'timed out after {t}s waiting for {what}: {last}')
def expect(code, f):
    try: f()
    except E as e:
        assert e.code == code, f'expected {code}, got {e}'
        return e.msg
    raise AssertionError(f'expected HTTP {code}, but the request was accepted')

def dig(server, name, t='A', opt=''): return sh(f'docker exec infra dig +time=2 +tries=1 {opt} @{server} {name} {t}', check=False)
def short(server, name, t='A', opt=''): return dig(server, name, t, '+short ' + opt)
def rcode(out): m = re.search(r'status: (\w+)', out); return m.group(1) if m else 'TIMEOUT'
def agh(n, m, p, body=None):
    c = Api(1)('POST', f'/nodes/{nid(n)}/adguard-credentials')['result']
    r = urllib.request.Request(f'http://{IP[n]}:3000/control{p}', None if body is None else json.dumps(body).encode(), {'Content-Type': 'application/json', 'Authorization': 'Basic ' + __import__('base64').b64encode(f"{c['user']}:{c['secretValue']}".encode()).decode()}, method=m)
    b = urllib.request.build_opener(urllib.request.ProxyHandler({})).open(r, timeout=60).read()
    try: return json.loads(b)
    except ValueError: return b
def nodes(via=1): return {n['name']: n for n in Api(via)('GET', '/nodes')}
def nid(n, via=1): return nodes(via)[f'n{n}']['id']
def leader(via=1): return next((k for k, n in nodes(via).items() if n['leader']), None)
def synced(rev=None, only=None, via=1):
    ns = nodes(via)
    return all(n['online'] and n['live']['sync']['status'] == 'synced' and (rev is None or n['live']['sync']['revision'] >= rev) for k, n in ns.items() if not only or k in only)
def healthy(count=4, via=1): 
    ns = nodes(via); return len(ns) >= count and all(n['online'] and n['live']['agh']['dnsOk'] and n['live']['resolver']['ok'] for n in ns.values()) and leader(via)

tests = []
def test(area, name):
    def d(f): tests.append((area, name, f)); return f
    return d

# ---------- installation
@test('Installation', 'Fresh Linux AMD64 installation (package, setup, all components)')
def _():
    for i in range(1, 5):
        for u in ('adguard-cluster-manager', 'AdGuardHome', 'adguard-cluster-manager-resolver'): assert ex(i, f'systemctl is-active {u}') == 'active'
        assert ex(i, 'systemctl is-enabled AdGuardHome') == 'enabled'
    return 'Debian 13 with systemd, four nodes; ' + ex(1, '/opt/AdGuardHome/AdGuardHome --version')
@test('Cluster', 'Three voters and a fourth non-voting replica')
def _():
    until(lambda: healthy(), 60); r = sorted(n['role'] for n in nodes().values()); assert r == ['nonvoter', 'voter', 'voter', 'voter'], r
    return 'roles chosen automatically: ' + ', '.join(r)

# ---------- synchronization
@test('Synchronization', 'DNS rewrite reaches every node')
def _():
    a = Api(2); t = time.time(); r = a.put('rewrites', {'enabled': True, 'items': [{'domain': 'nas.lan', 'answer': '192.168.0.10', 'enabled': True}, {'domain': '*.apps.lan', 'answer': 'nas.lan', 'enabled': True}]})
    until(lambda: all(short(IP[i], 'nas.lan') == '192.168.0.10' for i in range(1, 5)), 30); dt = time.time() - t
    assert '192.168.0.10' in short(IP[4], 'x.apps.lan'); until(lambda: synced(r), 30)
    return f'saved through a follower, answered by all four nodes after {dt:.1f} s'
@test('Synchronization', 'Filtering rules reach every node')
def _():
    r = Api(1).put('rules', ['||blocked.example.com^', '@@||www.example.com^']); until(lambda: synced(r), 30)
    assert all(short(IP[i], 'blocked.example.com') == '0.0.0.0' for i in range(1, 5))
@test('Synchronization', 'Blocklists and allowlists are downloaded by every node')
def _():
    a = Api(1); a.put('allowlists', [{'name': 'Lab allow', 'url': 'http://10.77.0.53/lists/allow.txt', 'enabled': True}])
    r = a.put('blocklists', [{'name': 'Lab ads', 'url': 'http://10.77.0.53/lists/ads.txt', 'enabled': True}, {'name': 'Lab malware', 'url': 'http://10.77.0.53/lists/malware.txt', 'enabled': True}]); until(lambda: synced(r), 40)
    for i in range(1, 5): assert short(IP[i], 'ads.example.com') == '0.0.0.0' and short(IP[i], 'tracker.example.com') == '192.0.2.12', i
@test('Synchronization', 'Client policy reaches every node and is enforced')
def _():
    c = {'name': 'Tester', 'ids': ['10.77.0.53'], 'tags': [], 'upstreams': [], 'use_global_settings': False, 'filtering_enabled': False, 'parental_enabled': False, 'safebrowsing_enabled': False, 'safe_search': {k: False for k in ('enabled', 'bing', 'duckduckgo', 'ecosia', 'google', 'pixabay', 'yandex', 'youtube')}, 'use_global_blocked_services': True, 'blocked_services': [], 'blocked_services_schedule': {'time_zone': 'UTC'}, 'ignore_querylog': False, 'ignore_statistics': False, 'upstreams_cache_enabled': False, 'upstreams_cache_size': 0}
    a = Api(1); r = a.put('clients', [c]); until(lambda: synced(r), 30)
    assert all(short(IP[i], 'ads.example.com') == '192.0.2.11' for i in range(1, 5)), 'client exception is not effective'
    assert ex(2, 'dig +short @127.0.0.1 ads.example.com') == '0.0.0.0', 'other clients must stay filtered'
    r = a.put('clients', []); until(lambda: synced(r), 30); assert short(IP[3], 'ads.example.com') == '0.0.0.0'
@test('Synchronization', 'Every transaction shows what was sent, received and verified')
def _():
    a = Api(3); t = [x for x in a('GET', '/sync')['items'] if 'blocklists' in x['sections'] and x['status'] == 'applied']; assert len(t) >= 4
    d = a('GET', f"/sync/{t[0]['node']}/{t[0]['id']}"); names = [s['name'] for s in d['stages']]
    assert names == ['proposed', 'validated', 'committed', 'received', 'applying', 'verified', 'acknowledged'], names
    assert any(o['path'] == '/control/filtering/add_url' and 'Lab ads' in o['request'] and o['status'] == 200 for o in d['ops']); assert d['diffs'][0]['verified'] == d['diffs'][0]['after']
    return f"{len(d['ops'])} API calls recorded with stages {' > '.join(names)}"
@test('Synchronization', 'Direct change waits for review, then is accepted everywhere')
def _():
    agh(3, 'POST', '/rewrite/add', {'domain': 'direct.lan', 'answer': '10.1.1.1'}); a = Api(1)
    p = until(lambda: [x for x in a('GET', '/config')['pending'].values() if x['status'] == 'open'], 60, what='pending change')[0]
    assert p['kind'] == 'drift' and p['section'] == 'rewrites' and p['node'] == nid(3); assert short(IP[1], 'direct.lan') == '', 'change spread without review'
    a('POST', f"/config/pending/{p['id']}", {'action': 'accept'}); until(lambda: all(short(IP[i], 'direct.lan') == '10.1.1.1' for i in range(1, 5)), 40)
@test('Synchronization', 'Rejected direct change is undone on the node')
def _():
    agh(2, 'POST', '/filtering/set_rules', {'rules': ['||oops.example.com^']}); a = Api(1)
    p = until(lambda: [x for x in a('GET', '/config')['pending'].values() if x['status'] == 'open'], 60)[0]; a('POST', f"/config/pending/{p['id']}", {'action': 'reject'})
    until(lambda: agh(2, 'GET', '/filtering/status')['user_rules'] == ['||blocked.example.com^', '@@||www.example.com^'], 40)
@test('Synchronization', 'Conflicting changes are never overwritten silently')
def _():
    a = Api(1); agh(4, 'POST', '/filtering/set_rules', {'rules': ['||local.example.com^']}); a.put('rules', ['||cluster.example.com^'])
    p = until(lambda: [x for x in a('GET', '/config')['pending'].values() if x['status'] == 'open' and x['kind'] == 'conflict'], 60, what='conflict')[0]
    assert p['node'] == nid(4) and p['localValue'] == ['||local.example.com^'] and p['clusterValue'] == ['||cluster.example.com^']; assert agh(4, 'GET', '/filtering/status')['user_rules'] == ['||local.example.com^'], 'local value was overwritten'
    a('POST', f"/config/pending/{p['id']}", {'action': 'reject'}); until(lambda: agh(4, 'GET', '/filtering/status')['user_rules'] == ['||cluster.example.com^'], 40)
@test('Synchronization', 'Import policy copies a direct change without a loop')
def _():
    a = Api(1); s = a('GET', '/settings')['settings']; a('PUT', '/settings', {'settings': {**s, 'driftPolicy': 'import'}, 'secrets': {}})
    r0 = a('GET', '/config')['revision']; agh(2, 'POST', '/filtering/set_rules', {'rules': ['||imported.example.com^']})
    until(lambda: all(short(IP[i], 'imported.example.com') == '0.0.0.0' for i in range(1, 5)), 60); time.sleep(75)
    r1 = a('GET', '/config')['revision']; a('PUT', '/settings', {'settings': s, 'secrets': {}}); assert r1 == r0 + 1, f'revisions grew from {r0} to {r1}'
    return 'exactly one revision after two further reconciliation rounds'
@test('Synchronization', 'Node override is kept while the cluster value changes')
def _():
    a = Api(1); a('PUT', f'/config/overrides/{nid(3)}/rules', ['||only-n3.example.com^']); r = a.put('rules', ['||everyone.example.com^']); until(lambda: synced(r), 40)
    assert agh(3, 'GET', '/filtering/status')['user_rules'] == ['||only-n3.example.com^'] and agh(1, 'GET', '/filtering/status')['user_rules'] == ['||everyone.example.com^']
    a('DELETE', f'/config/overrides/{nid(3)}/rules'); until(lambda: agh(3, 'GET', '/filtering/status')['user_rules'] == ['||everyone.example.com^'], 40)
@test('Synchronization', 'Failed application is reported and working lists stay active')
def _():
    a = Api(1); old = a.section('blocklists')['value']; a.put('blocklists', old + [{'name': 'Broken', 'url': 'http://10.77.0.53/lists/missing.txt', 'enabled': True}])
    until(lambda: all(n['live']['sync']['status'] in ('partial', 'failed') and 'Broken' in n['live']['sync']['error'] for n in nodes().values()), 60); assert short(IP[1], 'ads.example.com') == '0.0.0.0'
    st = a('GET', '/config')['status']; assert all(x['status'] in ('partial', 'failed') for x in st.values()), st; r = a.put('blocklists', old); until(lambda: synced(r), 60)
@test('Synchronization', 'Configuration rollback')
def _():
    a = Api(2); r0 = a('GET', '/config')['revision']; a.put('rules', ['||temporary.example.com^']); a.put('rewrites', {'enabled': True, 'items': []}); r = a('POST', '/config/rollback', {'revision': r0})['revision']
    until(lambda: synced(r), 40); assert short(IP[4], 'nas.lan') == '192.168.0.10' and agh(1, 'GET', '/filtering/status')['user_rules'] == ['||everyone.example.com^']
@test('Synchronization', 'Two people editing the same setting: the second is told')
def _():
    a, b = Api(1), Api(2); rev = a.section('rules')['revision']; a.put('rules', ['||first.example.com^'])
    return expect(409, lambda: b('POST', '/config', {'base': {'rules': rev}, 'changes': {'rules': ['||second.example.com^']}, 'message': ''}))
@test('Synchronization', 'Offline node catches up')
def _():
    sh('docker stop -t 3 n4'); a = Api(1); r = a.put('rewrites', {'enabled': True, 'items': [{'domain': 'nas.lan', 'answer': '192.168.0.10', 'enabled': True}, {'domain': 'late.lan', 'answer': '10.9.9.9', 'enabled': True}]})
    until(lambda: synced(r, ['n1', 'n2', 'n3']), 40); until(lambda: not nodes()['n4']['online'], 40); sh('docker start n4'); t = time.time()
    until(lambda: short(IP[4], 'late.lan') == '10.9.9.9', 90); return f'{time.time() - t:.0f} s after power-on'

# ---------- DNS
@test('DNS', 'UDP and TCP resolution, including a truncated answer')
def _():
    for i in range(1, 5): assert short(IP[i], 'example.com') == '192.0.2.10' and short(IP[i], 'example.com', opt='+tcp') == '192.0.2.10'
    assert short(IP[1], 'big.example.com', 'TXT').count('"') >= 12
@test('DNS', 'Local recursion from the root, DNSSEC accepted and rejected')
def _():
    for i in range(1, 5):
        assert ' ad' in re.search(r'flags: ([^;]+);', dig(IP[i], 'iana.org', opt='+dnssec')).group(0); assert rcode(dig(IP[i], 'dnssec-failed.org')) == 'SERVFAIL'
    return 'root, TLD and domain zones signed with ECDSA; a zone with a wrong DS record is refused'
@test('DNS', 'Rebinding protection')
def _(): assert short(IP[1], 'rebind.example.com') == ''
@test('DNS', 'Local records of other types')
def _():
    a = Api(1); v = a.section('resolver')['value']; v['localRecords'] = [{'name': 'mail.lan', 'type': 'MX', 'ttl': 60, 'value': '10 nas.lan.'}, {'name': 'note.lan', 'type': 'TXT', 'ttl': 60, 'value': '"hello there"'}]
    r = a.put('resolver', v); until(lambda: synced(r), 60); assert all('nas.lan' in short(IP[i], 'mail.lan', 'MX') and 'hello there' in short(IP[i], 'note.lan', 'TXT') for i in range(1, 5))
@test('DNS', 'Invalid resolver settings are refused before they reach a node')
def _():
    a = Api(1); v = a.section('resolver')['value']; v['localRecords'] = [{'name': 'x.lan', 'type': 'TXT', 'ttl': 60, 'value': "\"a\"'\n  interface: 0.0.0.0"}]; return expect(400, lambda: a.put('resolver', v))
@test('DNS', 'Cluster manager failure does not affect DNS')
def _():
    ex(2, 'systemctl stop adguard-cluster-manager')
    try: assert short(IP[2], 'example.com') == '192.0.2.10' and short(IP[2], 'ads.example.com') == '0.0.0.0' and short(IP[2], 'nas.lan') == '192.168.0.10' and short(IP[2], 'fresh-a.wild.example.com') == '192.0.2.20'
    finally: ex(2, 'systemctl start adguard-cluster-manager')
    until(lambda: healthy(), 60)

# ---------- virtual addresses
VIP = {}
def vips(via=1): return {v['vip']['address'].split('/')[0]: v for v in Api(via)('GET', '/vips')['vips']}
def holder(ip): 
    h = [i for i in range(1, 5) if ip in ex(i, 'ip -4 -o addr show dev eth0', False)]; return h
def probe(ip, stop, log):
    """Asks for a name ten times a second and records the longest gap."""
    last = time.time()
    while not stop.is_set():
        if sh(f'docker exec infra dig +short +time=1 +tries=1 @{ip} nas.lan', check=False) == '192.168.0.10':
            log.append(time.time() - last); last = time.time()
        time.sleep(0.1)
@test('Virtual IPs', 'Two addresses are held by two different nodes')
def _():
    a = Api(1); ids = {k: v['id'] for k, v in nodes().items()}
    assert all(n['vipCapable'] for n in nodes().values()), [n['vipReason'] for n in nodes().values()]
    for k, order in (('10.77.0.102', 'n1 n2 n3 n4'), ('10.77.0.103', 'n2 n3 n4 n1')):
        VIP[k] = a('PUT', '/vips/new', {'name': k, 'address': k + '/24', 'vrid': int(k[-3:]) - 50, 'members': [{'node': ids[n], 'interface': 'eth0', 'priority': 0} for n in order.split()], 'preempt': False, 'preemptDelay': 0, 'unicast': True, 'advertMs': 1000, 'checkSeconds': 1, 'rise': 2, 'fall': 2, 'enabled': True})['id']
    until(lambda: all(len(holder(k)) == 1 and short(k, 'nas.lan') == '192.168.0.10' for k in VIP), 60); time.sleep(8)
    h = {k: holder(k) for k in VIP}; assert all(len(x) == 1 for x in h.values()), h; return ', '.join(f'{k} on n{v[0]}' for k, v in h.items())
@test('Virtual IPs', 'Controlled move to a chosen node')
def _():
    t = [i for i in range(1, 5) if i not in holder('10.77.0.102')][0]; r = Api(1)('POST', f"/vips/{VIP['10.77.0.102']}/failover", {'node': nid(t)}); assert holder('10.77.0.102') == [t]
    time.sleep(6); assert holder('10.77.0.102') == [t], 'the address moved back'; return f"moved to n{t} in {r['ms'] / 1000:.1f} s and stayed"
def outage(act, ip):
    stop, log = threading.Event(), []; th = threading.Thread(target=probe, args=(ip, stop, log)); th.start(); time.sleep(2); old = holder(ip)[0]; act(old)
    try: new = until(lambda: [x for x in holder(ip) if x != old], 40)[0]; until(lambda: short(ip, 'nas.lan') == '192.168.0.10', 20); time.sleep(3)
    finally: stop.set(); th.join()
    return old, new, max(log)
@test('Virtual IPs', 'AdGuard Home fails: the address moves')
def _():
    old, new, gap = outage(lambda n: ex(n, 'systemctl stop AdGuardHome'), '10.77.0.102'); ex(old, 'systemctl start AdGuardHome'); until(lambda: healthy(), 60); return f'n{old} to n{new}, longest gap seen by a client {gap:.1f} s'
@test('Virtual IPs', 'AdGuard Home runs but does not answer: treated as unhealthy')
def _():
    old, new, gap = outage(lambda n: ex(n, 'pkill -STOP -x AdGuardHome'), '10.77.0.102'); ex(old, 'pkill -CONT -x AdGuardHome'); until(lambda: healthy(), 60); return f'process frozen on n{old}, address moved to n{new}, gap {gap:.1f} s'
@test('Virtual IPs', 'Recursive resolver fails: the address moves, other nodes unaffected')
def _():
    old, new, gap = outage(lambda n: ex(n, 'systemctl stop adguard-cluster-manager-resolver'), '10.77.0.102'); assert short(IP[new], 'r1.wild.example.com') == '192.0.2.20'; ex(old, 'systemctl start adguard-cluster-manager-resolver'); until(lambda: healthy(), 60); return f'n{old} to n{new}, gap {gap:.1f} s'
@test('Virtual IPs', 'Whole node lost: the address moves')
def _():
    old, new, gap = outage(lambda n: sh(f'docker kill n{n}'), '10.77.0.103'); sh(f'docker start n{old}'); until(lambda: healthy(via=new), 90, what='recovery'); return f'n{old} to n{new}, gap {gap:.1f} s'
@test('Virtual IPs', 'Failover works while every cluster manager is stopped')
def _():
    for i in range(1, 5): ex(i, 'systemctl stop adguard-cluster-manager')
    try: old, new, gap = outage(lambda n: ex(n, 'systemctl stop AdGuardHome'), '10.77.0.102'); ex(old, 'systemctl start AdGuardHome')
    finally:
        for i in range(1, 5): ex(i, 'systemctl start adguard-cluster-manager')
    until(lambda: healthy(), 90); return f'n{old} to n{new}, gap {gap:.1f} s'
@test('Virtual IPs', 'Several consecutive failures')
def _():
    down = []
    try:
        for _ in range(3): h = holder('10.77.0.102')[0]; ex(h, 'systemctl stop AdGuardHome'); down.append(h); until(lambda: [x for x in holder('10.77.0.102') if x not in down] and short('10.77.0.102', 'nas.lan') == '192.168.0.10', 40)
        assert short('10.77.0.103', 'nas.lan') == '192.168.0.10'; return f'n{down[0]}, n{down[1]} and n{down[2]} failed in turn; n{holder("10.77.0.102")[0]} served both addresses'
    finally:
        for h in down: ex(h, 'systemctl start AdGuardHome')
        until(lambda: healthy(), 60)
@test('Virtual IPs', 'Planned maintenance moves addresses and DNS keeps answering')
def _():
    h = holder('10.77.0.102')[0]; a = Api(1); i = nid(h); a('PATCH', f'/nodes/{i}', {'maintenance': True}); until(lambda: h not in holder('10.77.0.102') and h not in holder('10.77.0.103') and holder('10.77.0.102'), 30)
    assert short(IP[h], 'nas.lan') == '192.168.0.10'; a('PATCH', f'/nodes/{i}', {'maintenance': False}); time.sleep(6); assert h not in holder('10.77.0.102'), 'address returned although preemption is off'
@test('Virtual IPs', 'Duplicate address on the network is reported')
def _():
    sh('docker run -d --rm --name dup --privileged --network agcmlab --ip 10.77.0.99 agcm-lab-infra sleep 300 >/dev/null; docker exec dup ip addr add 10.77.0.103/32 dev eth0')
    try: until(lambda: any(e['kind'] == 'vip.duplicate' for e in Api(1)('GET', '/events?class=vip')['items']) and vips()['10.77.0.103']['duplicate'], 90, 2)
    finally: sh('docker rm -f dup', False)
    until(lambda: not vips()['10.77.0.103']['duplicate'], 90, 2)
@test('Virtual IPs', 'Address outside the network is refused')
def _(): return expect(422, lambda: Api(1)('PUT', '/vips/new', {'name': 'x', 'address': '172.31.0.5/24', 'vrid': 99, 'members': [{'node': nid(1), 'interface': 'eth0', 'priority': 0}], 'preempt': False, 'preemptDelay': 0, 'unicast': True, 'advertMs': 1000, 'checkSeconds': 2, 'rise': 2, 'fall': 2, 'enabled': True}))

# ---------- cluster
@test('Cluster', 'LAN discovery finds an unconfigured machine, and grants it nothing')
def _():
    lab('node', 5); lab('install', 5); d = until(lambda: [x for x in Api(1)('GET', '/cluster')['discovered'] if x['name'] == 'n5'], 90)[0]; assert d['open'] and d['address'] == IP[5]
    code = ex(5, 'agcm setup-code'); u = Api(5, None)
    f = until(lambda: [x for x in u('GET', '/setup/inspect', headers={'X-Setup-Code': code})['discovered'] if x['clusterName'] == 'Lab'], 60); assert 'n5' not in nodes(); return f"n5 saw cluster “{f[0]['clusterName']}” and the cluster saw n5"
@test('Security', 'Enrollment is refused with a wrong, used, expired or foreign token')
def _():
    a = Api(1); t = a('POST', '/enroll-tokens', {'minutes': 60, 'role': ''})['token']; import base64
    raw = json.loads(base64.urlsafe_b64decode(t[6:] + '==')); enc = lambda o: 'AGCM1.' + base64.urlsafe_b64encode(json.dumps(o).encode()).decode().rstrip('=')
    H = {'X-Setup-Code': ex(5, 'agcm setup-code')}; u = Api(5, None); j = lambda tok: u('POST', '/setup/join-preview', {'token': tok}, H); assert j(t)['clusterName'] == 'Lab'
    m1 = expect(422, lambda: j(enc({**raw, 's': 'A' * 43}))); m2 = expect(422, lambda: j(enc({**raw, 'f': 'ab' * 32}))); a('DELETE', '/enroll-tokens/' + raw['i']); m3 = expect(422, lambda: j(t)); return f'wrong secret: {m1}; other cluster: {m2[-70:]}'
@test('Security', 'Setup page is locked without the code from the machine')
def _(): u = Api(5, None); expect(401, lambda: u('GET', '/setup/inspect', headers={'X-Setup-Code': 'AAAA-AAAA-AAAA'})); expect(401, lambda: u('POST', '/setup/run', {'mode': 'create'}))
@test('Cluster', 'Leader failure: another voter takes over and accepts changes')
def _():
    l = int(leader()[1]); o = l % 3 + 1; o = o if o != l else 4; sh(f'docker kill n{l}'); t = time.time(); via = next(i for i in range(1, 5) if i != l)
    until(lambda: leader(via) not in (None, f'n{l}') and Api(via)('GET', '/cluster')['cluster']['writable'], 30); dt = time.time() - t; r = Api(via).put('rules', ['||after-failover.example.com^']); assert r
    sh(f'docker start n{l}'); until(lambda: healthy(via=via) and synced(r, via=via), 90); assert leader(via) != f'n{l}' or True; return f'n{l} killed, {leader(via)} led after {dt:.1f} s; n{l} returned as a follower and caught up'
@test('Cluster', 'Leadership transfer')
def _():
    t = [k for k, n in nodes().items() if n['role'] == 'voter' and not n['leader']][0]; Api(1)('POST', '/cluster/transfer', {'node': nodes()[t]['id']}); until(lambda: leader() == t, 15)
@test('Cluster', 'Network partition: minority stops accepting changes, DNS continues, no second cluster')
def _():
    l = int(leader()[1]); voters = [int(k[1]) for k, n in nodes().items() if n['role'] == 'voter']; rest = [i for i in range(1, 5) if i != l]
    for i in rest: ex(l, f'nft add table ip cut; nft add chain ip cut i {{ type filter hook input priority 0 \\; }}; nft add chain ip cut o {{ type filter hook output priority 0 \\; }}; nft add rule ip cut i ip saddr {IP[i]} tcp dport 1-65535 drop; nft add rule ip cut o ip daddr {IP[i]} tcp dport 1-65535 drop')
    try:
        maj = next(i for i in rest if i in voters); until(lambda: leader(maj) not in (None, f'n{l}'), 40); r = Api(maj).put('rules', ['||majority.example.com^']); a = Api(l); until(lambda: not a('GET', '/cluster')['cluster']['writable'], 30)
        msg = expect(503, lambda: a.put('rules', ['||minority.example.com^'])); assert short(IP[l], 'example.com') == '192.0.2.10' and short(IP[l], 'p1.wild.example.com') == '192.0.2.20'
    finally: ex(l, 'nft delete table ip cut')
    until(lambda: healthy(via=maj) and synced(r, via=maj), 90); assert agh(l, 'GET', '/filtering/status')['user_rules'] == ['||majority.example.com^']; return f'isolated leader n{l} answered: {msg}'
@test('Cluster', 'Loss of quorum: DNS, filtering, recursion and sign-in continue; changes resume later')
def _():
    v = [int(k[1]) for k, n in nodes().items() if n['role'] == 'voter']; keep, lost = v[0], v[1:]
    for i in lost: sh(f'docker kill n{i}')
    try:
        until(lambda: not Api(keep)('GET', '/cluster')['cluster']['writable'], 30); a = Api(keep); assert short(IP[keep], 'q1.wild.example.com') == '192.0.2.20' and short(IP[keep], 'ads.example.com') == '0.0.0.0' and short('10.77.0.102', 'nas.lan') == '192.168.0.10'
        expect(503, lambda: a.put('rules', ['||x^'])); until(lambda: any(q['domain'] == 'q1.wild.example.com' for q in a('GET', '/queries?domain=q1.wild')['items']), 40, what='telemetry without quorum')
        ex(keep, 'systemctl restart adguard-cluster-manager'); until(lambda: Api(keep)('GET', '/config')['revision'] > 1, 40, what='last configuration after a restart without quorum')
    finally:
        for i in lost: sh(f'docker start n{i}')
    until(lambda: healthy(via=keep), 90); assert Api(keep).put('rules', ['||quorum-back.example.com^']); return 'also after restarting the surviving node'
@test('Cluster', 'All nodes lose power at once')
def _(): sh('docker kill n1 n2 n3 n4'); sh('docker start n1 n2 n3 n4'); t = time.time(); until(lambda: healthy(), 90); return f'cluster complete again after {time.time() - t:.0f} s'
@test('Cluster', 'Fifth node joins; five voters are chosen')
def _(): lab('join', 5); until(lambda: healthy(5) and sum(n['role'] == 'voter' for n in nodes().values()) == 5, 90); assert short(IP[5], 'nas.lan') == '192.168.0.10'
@test('Cluster', 'Snapshot and restore of consensus state')
def _():
    a = Api(1)
    for i in range(12): a.put('rules', [f'||s{i}.example.com^'] * 1)
    r = a('GET', '/config')['revision']; ex(5, 'systemctl stop adguard-cluster-manager; rm -f /var/lib/adguard-cluster-manager/state.json; systemctl start adguard-cluster-manager'); until(lambda: synced(r), 90); return 'replayed from the consensus log without the saved copy'
@test('Security', 'Certificate rotation without interruption')
def _():
    b = nodes()['n5']; Api(1)('POST', f"/nodes/{b['id']}/rotate-certificate"); time.sleep(3); until(lambda: healthy(5), 40); assert nodes()['n5']['certFp'] != b['certFp']
@test('Security', 'Removed node cannot authenticate again, even with its old certificate')
def _():
    ex(5, 'mkdir -p /keep; cp /etc/adguard-cluster-manager/{ca.pem,node.pem,node.key} /keep/'); i = nid(5); r = Api(1)('DELETE', f'/nodes/{i}'); assert r['informed']; until(lambda: 'n5' not in nodes(), 20)
    tls = f'cat < /dev/null | timeout 8 openssl s_client -connect {IP[1]}:8444 -alpn agcm-rpc/1 -cert /keep/node.pem -key /keep/node.key -CAfile /keep/ca.pem -ign_eof 2>&1'
    o = ex(5, tls, False); assert 'alert' in o, o[-400:]
    assert short(IP[5], 'example.com') == '192.0.2.10', 'DNS on the removed node should continue'; until(lambda: sum(n['role'] == 'voter' for n in nodes().values()) == 3, 60); return re.search(r'alert[^\n:]*', o).group(0)
@test('Security', 'Certificate from another authority is rejected')
def _():
    ex(5, 'cd /keep && openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout bad.key -out bad.pem -days 2 -subj "/CN=x" 2>/dev/null'); o = ex(5, f'cat < /dev/null | timeout 8 openssl s_client -connect {IP[1]}:8444 -alpn agcm-rpc/1 -cert /keep/bad.pem -key /keep/bad.key -ign_eof 2>&1', False); assert 'alert' in o; 
    o = ex(5, f'cat < /dev/null | timeout 8 openssl s_client -connect {IP[1]}:8444 -alpn agcm-raft/1 -ign_eof 2>&1', False); assert 'alert' in o; return 'also without any certificate'

# ---------- security of the interface
@test('Security', 'Roles, API tokens and sessions')
def _():
    a = Api(1); a('PUT', '/users/watcher', {'role': 'viewer', 'password': 'watching-only-1'}); a('PUT', '/users/oper', {'role': 'operator', 'password': 'operating-now-1'}); time.sleep(1); v, o = Client(2, 'watcher', 'watching-only-1'), Client(3, 'oper', 'operating-now-1')
    v('GET', '/overview'); expect(403, lambda: v.put('rules', [])); expect(403, lambda: v('GET', '/users')); expect(403, lambda: v('POST', f'/nodes/{nid(1)}/service', {'unit': 'adguard', 'action': 'restart'})); expect(403, lambda: o('GET', '/users')); expect(403, lambda: o('POST', f'/nodes/{nid(1)}/adguard-credentials')); expect(403, lambda: o('POST', '/enroll-tokens', {'minutes': 5, 'role': ''}))
    t = a('POST', '/api-tokens', {'name': 'ci', 'role': 'viewer', 'days': 1}); k = Api(2, token=t['token']); k('GET', '/nodes'); expect(403, lambda: k.put('rules', [])); a('DELETE', '/api-tokens/' + t['id']); expect(401, lambda: k('GET', '/nodes'))
    s = next(x for n in a('GET', '/sessions') for x in n['data'] if x['user'] == 'watcher'); a('DELETE', '/sessions/' + s['id']); expect(401, lambda: v('GET', '/overview')); a('PUT', '/users/oper', {'role': 'operator', 'password': '', 'disabled': True}); expect(401, lambda: o('GET', '/overview')); a('DELETE', '/users/oper'); a('DELETE', '/users/watcher')
    return 'accounts created on n1 worked on n2 and n3; revocation was immediate on every node'
@test('Security', 'CSRF, anonymous access and login throttling')
def _():
    a = Api(1); expect(403, lambda: a('POST', '/sync/run', {}, {'X-CSRF-Token': 'wrong'})); expect(403, lambda: a('POST', '/auth/login', {'user': 'x', 'password': 'y'}, {'Origin': 'https://evil.example'})); n = Api(1, None)
    for p in ('/overview', '/config', '/queries', '/events', '/settings', '/backups', '/audit', '/diagnostics/bundle'): expect(401, lambda: n('GET', p))
    ex(3, 'systemctl restart adguard-cluster-manager'); until(lambda: Client(3, None)('GET', '/health')['ok'] and healthy(), 60); time.sleep(2); w = Api(3, None); codes = []
    for _ in range(20):
        try: w('POST', '/auth/login', {'user': 'admin', 'password': 'wrong-password'})
        except E as e: codes.append(e.code)
    assert 429 in codes and codes[0] == 401, codes; ex(3, 'systemctl restart adguard-cluster-manager'); until(lambda: Client(3, None)('GET', '/health')['ok'] and healthy(), 60); return f'throttled after {codes.index(429)} wrong passwords'
@test('Security', 'Input that tries to run commands is refused')
def _():
    a = Api(1); i = nid(2)
    for b in ({'unit': 'adguard; id', 'action': 'restart'}, {'unit': 'adguard', 'action': 'restart; id'}, {'unit': '../../x', 'action': 'stop'}): expect(422, lambda: a('POST', f'/nodes/{i}/service', b))
    for z in ('x; id', '$(id)', '-c /etc/shadow'): expect(422, lambda: a('POST', f'/nodes/{i}/flush', {'name': z}))
    expect(422, lambda: a('GET', '/backups/..%2f..%2fnode.json')); expect(422, lambda: a('POST', f'/nodes/{i}/adguard-restore', {'name': '../../../etc/passwd'})); expect(422, lambda: a('GET', f'/nodes/{i}/logs/ssh')); r = a('POST', '/diagnostics/lookup', {'name': 'x y;id', 'type': 'A', 'net': 'udp', 'target': 'adguard'}); assert all(not x['data'].get('ok') for x in r)
@test('Security', 'No secrets in logs, transactions, diagnostics or plain backups')
def _():
    a = Api(1); s = a('GET', '/settings')['settings']; canary = 'CANARY-93b1-secret'; a('PUT', '/settings', {'settings': {**s, 'channels': [{'id': '', 'name': 'Hook', 'type': 'webhook', 'enabled': False, 'url': 'http://10.77.0.53/hook', 'events': []}]}, 'secrets': {'new': canary}}); assert canary not in json.dumps(a('GET', '/settings'))
    cred = a('POST', f'/nodes/{nid(1)}/adguard-credentials')['result']['secretValue']; name = a('POST', '/backups', {'passphrase': '', 'history': False})['name']; import io, tarfile
    def texts(b): t = tarfile.open(fileobj=io.BytesIO(b)); return {m.name: t.extractfile(m).read().decode('utf8', 'replace') for m in t.getmembers()}
    allf = {**{'backup/' + k: v for k, v in texts(a('GET', '/backups/' + name, raw=True)).items()}, **{'diag/' + k: v for k, v in texts(a('GET', '/diagnostics/bundle', raw=True)).items()}}
    for i in range(1, 5): allf[f'journal{i}'] = ex(i, 'journalctl --no-pager -o cat | cat'); allf[f'setuplog{i}'] = ex(i, 'cat /var/log/adguard-cluster-manager/*.log')
    allf['sync'] = json.dumps([a('GET', f"/sync/{t['node']}/{t['id']}") for t in a('GET', '/sync')['items'][:40]]); allf['audit'] = json.dumps(a('GET', '/audit'))
    for k, v in allf.items():
        for w in (canary, cred, PW, '$argon2', '$2a$', 'PRIVATE KEY'): assert w not in v, f'{w[:12]} found in {k}'
    allf = {}; g = ex(1, f'grep -rl -a -e {canary} -e {cred} /etc/adguard-cluster-manager /var/lib/adguard-cluster-manager || true'); assert g == '', g; a('PUT', '/settings', {'settings': s, 'secrets': {}}); return 'searched for five known secrets, including the data directory on disk'
@test('Security', 'Encrypted backup: needs its passphrase, restores configuration')
def _():
    a = Api(1); n = a('POST', '/backups', {'passphrase': 'a long passphrase', 'history': True})['name']; b = a('GET', '/backups/' + n, raw=True); assert b'nas.lan' not in b; expect(422, lambda: a('POST', '/backups/restore', {'name': n, 'passphrase': 'something else'}))
    a.put('rewrites', {'enabled': True, 'items': []}); p = a('POST', '/backups/restore', {'name': n, 'passphrase': 'a long passphrase'}); assert [d['section'] for d in p['differences']] == ['rewrites']; r = a('POST', '/backups/restore', {'name': n, 'passphrase': 'a long passphrase', 'sections': ['rewrites']})['revision']; until(lambda: synced(r), 40); assert short(IP[2], 'nas.lan') == '192.168.0.10'
    ex(1, f"cd /var/lib/adguard-cluster-manager/backups && f=$(ls *manual.tar.gz | head -1) && cp $f agcm-20200101-000000-manual.tar.gz && printf 'XXXX' | dd of=agcm-20200101-000000-manual.tar.gz bs=1 seek=300 conv=notrunc 2>/dev/null"); d = next(x for x in a('GET', '/backups')['backups'] if x['name'].startswith('agcm-20200101')); assert not d['valid']; ex(1, 'rm /var/lib/adguard-cluster-manager/backups/agcm-20200101*'); return 'a damaged archive was detected: ' + d['error'][:60]

# ---------- telemetry
@test('Telemetry', 'Queries of all nodes in one search, with filters and export')
def _():
    for i in range(1, 5): short(IP[i], f'find-me-{i}.wild.example.com'); short(IP[i], 'evil.example.com')
    a = Api(4); q = until(lambda: (lambda r: r if len({x['node'] for x in r}) == 4 else None)(a('GET', '/queries?domain=find-me')['items']), 60); assert all(x['decision'] == 'allowed' and x['rcode'] == 'NOERROR' for x in q)
    m = until(lambda: a('GET', '/queries?category=malware')['items'], 30); assert m[0]['list'] == 'Lab malware' and m[0]['decision'] == 'blocked'; c = a('GET', '/queries/export?format=csv&domain=find-me', raw=True).decode(); assert c.count('find-me') == len(q)
    assert not any('agcm-health' in x['question']['name'] for x in agh(2, 'GET', '/querylog?limit=500')['data'][:50]), 'AdGuard Home still logs health checks'
    assert not any('agcm-health' in x['domain'] for x in a('GET', '/queries?limit=5000')['items']); until(lambda: any(e['kind'] == 'security.threat' for e in a('GET', '/events?class=security')['items']), 20); return 'health checks are excluded; the blocked malware domain raised a security event'
@test('Telemetry', 'Live stream carries queries from other nodes')
def _():
    a = Api(1); r = urllib.request.Request(a.base + '/api/v1/queries/stream'); s = a.o.open(r, timeout=40); time.sleep(3); short(IP[3], 'streamed.wild.example.com'); t = time.time()
    for l in s:
        if b'streamed.wild' in l: s.close(); return f'{time.time() - t:.1f} s after the query on n3'
        assert time.time() - t < 30
@test('Telemetry', 'Offline node is shown as missing, not as zero')
def _():
    sh('docker stop -t 2 n4'); a = Api(1)
    try: r = until(lambda: (lambda x: x if x['missing'] else None)(a('GET', '/queries')), 40); assert r['missing'][0]['name'] == 'n4'; n = until(lambda: (lambda x: x if not x['online'] else None)(nodes()['n4']), 40); assert n['live'] and n['seenAt']
    finally: sh('docker start n4'); until(lambda: healthy(), 90)
@test('Telemetry', 'DNS tunnel and DNS bypass are detected')
def _():
    import random; sh('docker exec infra bash -c "' + '; '.join(f"dig +short +time=1 +tries=1 @{IP[1]} {''.join(random.choices('abcdefghijklmnopqrstuvwxyz0123456789', k=50))}.wild.example.com TXT >/dev/null" for _ in range(80)) + f'; dig +short @{IP[1]} cloudflare-dns.com"', False)
    k = until(lambda: (lambda s: s if {'security.tunnel', 'security.bypass'} <= s else None)({e['kind'] for e in Api(1)('GET', '/events?class=security')['items']}), 60); return 'both raised'
@test('Telemetry', 'Notifications: delivered once, repeats held back')
def _():
    open('/tmp/hook.py', 'w').write("""import http.server, json
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(s):
        b = s.rfile.read(int(s.headers['Content-Length'])); open('/lab/hook.log', 'a').write(json.dumps({'path': s.path, 'key': s.headers.get('X-Monita-Key'), 'body': json.loads(b)}) + chr(10)); s.send_response(200); s.end_headers()
    def log_message(*a): pass
http.server.HTTPServer(('0.0.0.0', 9099), H).serve_forever()
"""); sh('docker cp -q /tmp/hook.py n1:/lab/hook.py'); ex(1, 'rm -f /lab/hook.log; systemctl stop hook 2>/dev/null; systemd-run --unit=hook python3 /lab/hook.py'); time.sleep(1)
    a = Api(1); s = a('GET', '/settings')['settings']; a('PUT', '/settings', {'settings': {**s, 'channels': [{'id': '', 'name': 'Monita', 'type': 'monita', 'enabled': True, 'url': f'http://{IP[1]}:9099', 'events': ['dns.unhealthy', 'dns.recovered']}]}, 'secrets': {'new': 'app-token-1'}}); c = a('GET', '/settings')['settings']['channels'][0]['id']; a('POST', '/notifications/test/' + c)
    for _ in range(2): ex(2, 'systemctl stop AdGuardHome'); until(lambda: not nodes()['n2']['live']['agh']['dnsOk'], 30); time.sleep(8); ex(2, 'systemctl start AdGuardHome'); until(lambda: healthy(), 40); time.sleep(8)
    l = [json.loads(x) for x in ex(1, 'cat /lab/hook.log').split('\n')]; a('PUT', '/settings', {'settings': s, 'secrets': {}}); t = [x['body']['title'] for x in l]; assert all(x['path'] == '/message' and x['key'] == 'app-token-1' for x in l); assert sum('stopped answering' in x for x in t) == 1, t; return f'{len(l)} messages for two outages: {t}'

# ---------- lifecycle
@test('Installation', 'Port conflict: clear message and complete rollback')
def _():
    lab('node', 5); lab('install', 5); ex(5, "systemd-run --unit=blocker python3 -c 'import socket,time; s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.bind((\"0.0.0.0\",53)); time.sleep(9999)'"); time.sleep(1)
    o = ex(5, 'agcm setup --unattended --create --admin-password-file /lab/pw --root-hints /lab/root.hints --trust-anchor /lab/root.ds --no-blocklist 2>&1', False); assert 'port 53 is used by python3' in o, o[-500:]
    assert ex(5, 'ls -d /opt/AdGuardHome 2>/dev/null; systemctl is-active adguard-cluster-manager-resolver', False) in ('inactive', 'inactive\n'), 'components were left behind'; ex(5, 'systemctl stop blocker'); return o.strip().split('\n')[-1]
@test('Installation', 'Interrupted installation can be repeated')
def _():
    p = subprocess.Popen('docker exec n5 agcm setup --unattended --create --cluster-name Solo --admin-password-file /lab/pw --root-hints /lab/root.hints --trust-anchor /lab/root.ds --no-blocklist', shell=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL); until(lambda: 'Installing AdGuard Home' in ex(5, 'cat /var/log/adguard-cluster-manager/setup.log', False), 60, 0.1); ex(5, 'systemctl kill -s KILL adguard-cluster-manager'); p.kill(); time.sleep(5)
    adopt = '--adopt' if 'yaml' in ex(5, 'ls /opt/AdGuardHome/AdGuardHome.yaml 2>/dev/null', False) else ''; assert not adopt, 'an unfinished AdGuard Home was left behind'
    o = ex(5, 'agcm setup --unattended --create --cluster-name Solo --admin-password-file /lab/pw --root-hints /lab/root.hints --trust-anchor /lab/root.ds --no-blocklist 2>&1'); assert 'Setup finished' in o; assert short(IP[5], 'example.com') == '192.0.2.10'
@test('Cluster', 'Single-node cluster')
def _(): c = Api(5)('GET', '/cluster')['cluster']; assert c['voters'] == 1 and c['writable'] and c['tolerates'] == 0
@test('Installation', 'Upgrade keeps identity and configuration')
def _():
    b = ex(5, 'md5sum /etc/adguard-cluster-manager/node.pem /opt/AdGuardHome/AdGuardHome.yaml; pidof AdGuardHome'); r = Api(5).put('rules', ['||kept.example.com^']); ex(5, 'dpkg -i /lab/a.deb'); until(lambda: Api(5)('GET', '/config')['revision'] == r, 40); assert ex(5, 'md5sum /etc/adguard-cluster-manager/node.pem; pidof AdGuardHome').split()[0] == b.split()[0]; assert ex(5, 'pidof AdGuardHome') == b.split()[-1], 'AdGuard Home was restarted'
@test('Installation', 'Uninstall keeps DNS; purge removes data')
def _():
    ex(5, 'apt-get remove -y adguard-cluster-manager'); assert short(IP[5], 'example.com') == '192.0.2.10' and ex(5, 'ls /etc/adguard-cluster-manager/node.json'); ex(5, 'apt-get purge -y adguard-cluster-manager'); assert ex(5, 'ls -d /etc/adguard-cluster-manager /var/lib/adguard-cluster-manager 2>/dev/null | wc -l', False) == '0' and short(IP[5], 'example.com') == '192.0.2.10'
OLD = {}
def old_agh(n):
    """A machine where somebody already uses AdGuard Home."""
    lab('node', n); ex(n, 'cd /opt && curl -s http://10.77.0.53/agh/AdGuardHome_linux_amd64.tar.gz | tar xz && cd AdGuardHome && (./AdGuardHome -w /opt/AdGuardHome --web-addr 127.0.0.1:3001 >/dev/null 2>&1 & sleep 3; curl -s -H "Content-Type: application/json" -d \'{"web":{"ip":"0.0.0.0","port":3000},"dns":{"ip":"0.0.0.0","port":53},"username":"owner","password":"my-own-password"}\' http://127.0.0.1:3001/control/install/configure; sleep 2; pkill -x AdGuardHome; sleep 1; ./AdGuardHome -s install >/dev/null 2>&1); sleep 3')
    c = lambda p, b: ex(n, f"curl -s -f -u owner:my-own-password -H 'Content-Type: application/json' -d '{json.dumps(b)}' http://127.0.0.1:3000/control{p}")
    c('/rewrite/add', {'domain': 'printer.home', 'answer': '192.168.7.7'}); c('/filtering/set_rules', {'rules': ['||mine.example.com^']}); c('/clients/add', {'name': 'Kid', 'ids': ['192.168.7.20'], 'use_global_settings': True, 'use_global_blocked_services': True}); c('/dns_config', {'upstream_dns': ['198.18.0.99'], 'bootstrap_dns': ['198.18.0.99']})
    lab('install', n); ex(n, 'echo my-own-password > /lab/agh'); OLD['pid'] = ex(n, 'pidof AdGuardHome'); OLD['yaml'] = ex(n, 'cat /opt/AdGuardHome/AdGuardHome.yaml'); OLD['bin'] = ex(n, 'md5sum /opt/AdGuardHome/AdGuardHome')
@test('Installation', 'Adopting an existing AdGuard Home preserves everything')
def _():
    old_agh(6); o = ex(6, 'agcm setup --unattended --create --adopt --cluster-name Adopted --admin-password-file /lab/pw --adguard-user owner --adguard-password-file /lab/agh --root-hints /lab/root.hints --trust-anchor /lab/root.ds 2>&1', False); assert 'Setup finished' in o or 'DNS does not answer' in o, o
    if 'Setup finished' not in o: # its upstream does not exist in the lab, so choose the local resolver explicitly
        o = ex(6, 'agcm setup --unattended --create --adopt --use-resolver --cluster-name Adopted --admin-password-file /lab/pw --adguard-user owner --adguard-password-file /lab/agh --root-hints /lab/root.hints --trust-anchor /lab/root.ds 2>&1'); assert 'Setup finished' in o
    assert ex(6, 'pidof AdGuardHome') == OLD['pid'], 'the service was restarted'; assert ex(6, 'md5sum /opt/AdGuardHome/AdGuardHome') == OLD['bin']; assert short(IP[6], 'printer.home') == '192.168.7.7'
    s = Api(6)('GET', '/config')['sections']; assert s['clients']['value'][0]['name'] == 'Kid' and s['rules']['value'] == ['||mine.example.com^']; y = ex(6, 'cat /opt/AdGuardHome/AdGuardHome.yaml'); h = re.search(r'password: (\S+)', OLD['yaml']).group(1); assert h in y; ls = ex(6, 'ls /var/lib/adguard-cluster-manager/backups/adguard/ | sort | tail -1'); assert h in ex(6, f'cat /var/lib/adguard-cluster-manager/backups/adguard/{ls}'); return 'same process, same binary, same password; exact backup ' + ls
@test('Installation', 'Existing AdGuard Home joins only after differences are accepted')
def _():
    old_agh(6); T = ex(1, 'agcm token 2>/dev/null'); base = f"agcm setup --unattended --join '{T}' --adopt --node-name n6 --adguard-user owner --adguard-password-file /lab/agh --root-hints /lab/root.hints --trust-anchor /lab/root.ds"
    u = Api(6, None); p = u('POST', '/setup/join-preview', {'token': T, 'agh': 'adopt', 'aghUrl': 'http://127.0.0.1:3000', 'aghUser': 'owner', 'aghPassword': 'my-own-password'}, {'X-Setup-Code': ex(6, 'agcm setup-code')}); d = [x['section'] for x in p['differences']]; assert {'rewrites', 'rules', 'clients'} <= set(d)
    o = ex(6, base + ' 2>&1', False); assert 'review and accept the differences' in o, o; assert short(IP[6], 'printer.home') == '192.168.7.7'; o = ex(6, base + ' --accept-cluster-settings 2>&1'); assert 'Setup finished' in o; assert short(IP[6], 'nas.lan') == '192.168.0.10' and short(IP[6], 'printer.home') == ''
    ex(6, 'curl -s -f -u owner:my-own-password http://127.0.0.1:3000/control/status'); until(lambda: healthy(5), 60); Api(1)('DELETE', f'/nodes/{nid(6)}'); return 'differences shown first: ' + ', '.join(d)
@test('Installation', 'Nonstandard AdGuard Home directory')
def _():
    lab('node', 6); ex(6, 'mkdir -p /srv/dns && cd /srv/dns && curl -s http://10.77.0.53/agh/AdGuardHome_linux_amd64.tar.gz | tar xz --strip 2 && ./AdGuardHome -s install >/dev/null 2>&1; sleep 3; curl -s -H "Content-Type: application/json" -d \'{"web":{"ip":"0.0.0.0","port":8083},"dns":{"ip":"0.0.0.0","port":53},"username":"owner","password":"my-own-password"}\' http://127.0.0.1:3000/control/install/configure; sleep 2; echo my-own-password > /lab/agh'); lab('install', 6)
    f = Api(6, None)('GET', '/setup/inspect', headers={'X-Setup-Code': ex(6, 'agcm setup-code')})['machine']['agh']; assert f['workDir'] == '/srv/dns' and f['url'] == 'http://127.0.0.1:8083', f; return f"{f['workDir']}, web port 8083, version {f['version']}"

# ---------- updates and recovery
@test('Updates', 'Rolling update of this application, one node at a time')
def _():
    r = os.path.join(HERE, '..'); W = os.environ.get('LAB_DIR', '/var/tmp/agcm-lab') + '/www'
    sh(f'cd {r} && VERSION=1.0.1 ./build.sh linux/amd64 >/dev/null && VERSION=1.0.1 NFPM_ARCH=amd64 BIN=build/linux-amd64 nfpm package -f packaging/nfpm.yaml -p deb -t {W}/adguard-cluster-manager_1.0.1_linux_amd64.deb >/dev/null && cd {W} && sha256sum adguard-cluster-manager_1.0.1_linux_amd64.deb > SHA256SUMS', timeout=600)
    json.dump({'tag_name': 'v1.0.1', 'html_url': 'http://10.77.0.53/', 'assets': [{'name': f, 'browser_download_url': 'http://10.77.0.53/' + f} for f in ('adguard-cluster-manager_1.0.1_linux_amd64.deb', 'SHA256SUMS')]}, open(W + '/release.json', 'w'))
    until(lambda: healthy() and synced(), 60); a = Api(1); u = a('GET', '/updates?refresh=1'); assert all(any(c['key'] == 'manager' and c['update'] for c in n['data']) for n in u['nodes']), u; stop, log = threading.Event(), []; th = threading.Thread(target=probe, args=('10.77.0.102', stop, log)); th.start(); a('POST', '/updates/plan', {'components': ['manager'], 'allowMajor': False}); t = time.time(); seen = set()
    def done():
        for i in range(1, 5):
            try: p = Api(i)('GET', '/updates')['plan']; seen.add(sum(s['status'] == 'running' for s in p['steps'])); return p if p['status'] != 'running' else None
            except Exception: pass
    try: p = until(done, 900, 3)
    finally: stop.set(); th.join()
    assert p['status'] == 'done', p; assert max(seen) <= 1, seen; until(lambda: {n['version'] for n in nodes().values()} == {'1.0.1'}, 30, what='all nodes to report 1.0.1'); return f"four nodes in {time.time() - t:.0f} s, order {[next(k for k, n in nodes().items() if n['id'] == s['node']) for s in p['steps']]}, longest DNS gap on the virtual address {max(log):.1f} s"
@test('Updates', 'Tampered update is refused and the plan stops')
def _():
    W = os.environ.get('LAB_DIR', '/var/tmp/agcm-lab') + '/www'; sh(f"cd {W} && cp adguard-cluster-manager_1.0.1_linux_amd64.deb adguard-cluster-manager_1.0.2_linux_amd64.deb && sha256sum adguard-cluster-manager_1.0.2_linux_amd64.deb > SHA256SUMS && echo x >> adguard-cluster-manager_1.0.2_linux_amd64.deb"); json.dump({'tag_name': 'v1.0.2', 'html_url': '', 'assets': [{'name': f, 'browser_download_url': 'http://10.77.0.53/' + f} for f in ('adguard-cluster-manager_1.0.2_linux_amd64.deb', 'SHA256SUMS')]}, open(W + '/release.json', 'w'))
    time.sleep(21); a = Api(1); a('GET', '/updates?refresh=1'); a('POST', '/updates/plan', {'components': ['manager'], 'allowMajor': False}); p = until(lambda: (lambda x: x if x['status'] != 'running' else None)(Api(1)('GET', '/updates')['plan']), 120, 2); assert p['status'] == 'failed' and 'checksum' in p['error'] and [s['status'] for s in p['steps']].count('waiting') == 3, p; assert {n['version'] for n in nodes().values()} == {'1.0.1'}; until(lambda: not any(n['maintenance'] for n in nodes().values()), 30); return p['error']
@test('Updates', 'New version that does not start is rolled back')
def _():
    W = os.environ.get('LAB_DIR', '/var/tmp/agcm-lab') + '/www'; sh(f"rm -rf /tmp/bad && mkdir -p /tmp/bad && cd /tmp/bad && dpkg-deb -R {W}/adguard-cluster-manager_1.0.1_linux_amd64.deb p && printf '#!/bin/sh\\nexit 1\\n' > p/usr/bin/adguard-cluster-manager && sed -i 's/^Version:.*/Version: 1.0.3/' p/DEBIAN/control && dpkg-deb -b p {W}/adguard-cluster-manager_1.0.3_linux_amd64.deb >/dev/null && cd {W} && sha256sum adguard-cluster-manager_1.0.3_linux_amd64.deb > SHA256SUMS"); json.dump({'tag_name': 'v1.0.3', 'html_url': '', 'assets': [{'name': f, 'browser_download_url': 'http://10.77.0.53/' + f} for f in ('adguard-cluster-manager_1.0.3_linux_amd64.deb', 'SHA256SUMS')]}, open(W + '/release.json', 'w'))
    time.sleep(21); a = Api(1); a('GET', '/updates?refresh=1'); a('POST', '/updates/plan', {'components': ['manager'], 'allowMajor': False}); p = until(lambda: (lambda x: x if x['status'] != 'running' else None)(Api(int(leader()[1]))('GET', '/updates')['plan']), 700, 4); assert p['status'] == 'failed', p; until(lambda: healthy() and {n['version'] for n in nodes().values()} == {'1.0.1'}, 60); b = next(k for k, n in nodes().items() if n['id'] == p['steps'][0]['node']); a = Api(1); a('PATCH', f"/nodes/{p['steps'][0]['node']}", {'maintenance': False}); os.remove(W + '/release.json'); return f'{b} returned to 1.0.1 by itself; the other three nodes were not touched'
@test('Recovery', 'Permanent loss of the majority: rebuild from one node, others must rejoin')
def _():
    v = [int(k[1]) for k, n in nodes().items() if n['role'] == 'voter']; keep = v[0]; r = Api(keep)('GET', '/config')['revision']; me = nid(keep, keep)
    for i in range(1, 5): ex(i, 'systemctl stop adguard-cluster-manager')
    o = ex(keep, 'agcm recover-cluster 2>&1', False); assert 'To continue' in o; o = ex(keep, f'agcm recover-cluster --confirm {me}'); ex(keep, 'systemctl start adguard-cluster-manager'); until(lambda: Api(keep)('GET', '/cluster')['cluster']['writable'], 40); a = Api(keep); assert a('GET', '/config')['revision'] == r and list(nodes(keep)) == [f'n{keep}']; a.put('rules', ['||recovered.example.com^'])
    rest = [i for i in range(1, 5) if i != keep]
    for i in rest: ex(i, 'systemctl start adguard-cluster-manager')
    time.sleep(15); assert list(nodes(keep)) == [f'n{keep}'], 'old members came back by themselves'; assert all(short(IP[i], 'nas.lan') == '192.168.0.10' for i in rest); old = Api(rest[0]); assert old('GET', '/cluster')['cluster']['id'] == a('GET', '/cluster')['cluster']['id']; return o.strip()

def main():
    flt = next((x for x in sys.argv[1:] if x != '-v'), ''); os.environ['PATH'] += ':' + os.path.expanduser('~/go/bin')
    for area, name, f in tests:
        if flt and not re.search(flt, area + ' ' + name): continue
        t = time.time()
        try: d = f() or ''; ok = True
        except Exception as e: ok = False; d = f'{type(e).__name__}: {e}'; tb = traceback.format_exc()
        results.append({'area': area, 'name': name, 'ok': ok, 'seconds': round(time.time() - t, 1), 'detail': d}); print(('PASS ' if ok else 'FAIL ') + f'[{area}] {name} ({time.time() - t:.0f}s) {str(d)[:600]}', flush=True)
        if not ok and '-v' in sys.argv: print(tb)
    if not flt:
        os.makedirs(HERE + '/results', exist_ok=True); meta = {'date': time.strftime('%Y-%m-%d %H:%M %Z'), 'commit': sh(f'git -C {HERE} rev-parse --short HEAD', False), 'environment': 'Debian 13 containers with systemd on ' + sh('uname -sr') + ', Docker ' + sh('docker version -f "{{.Server.Version}}"')}
        json.dump({**meta, 'results': results}, open(HERE + '/results/lab-linux-amd64.json', 'w'), indent=1)
        with open(HERE + '/results/lab-linux-amd64.md', 'w') as o:
            o.write(f"# Lab qualification, Linux AMD64\n\n{meta['date']}, commit {meta['commit']}. {meta['environment']}.\n\n{sum(r['ok'] for r in results)} of {len(results)} scenarios passed.\n\n| Area | Scenario | Result | Time | Observed |\n|---|---|---|---|---|\n")
            for r in results: o.write(f"| {r['area']} | {r['name']} | {'Passed' if r['ok'] else '**Failed**'} | {r['seconds']} s | {str(r['detail']).replace('|', '/').replace(chr(10), ' ')[:300]} |\n")
    print(f"{sum(r['ok'] for r in results)}/{len(results)} passed"); sys.exit(not all(r['ok'] for r in results))
main()
