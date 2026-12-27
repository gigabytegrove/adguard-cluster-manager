#!/usr/bin/env python3
"""Interface tests in a real browser against the lab cluster.

Checks every page in light, dark and at 360 px for script errors, overflow and WCAG
2.2 AA violations (axe-core), then operates the controls. Usage: ui.py [screenshot-dir]
"""
import json, os, re, subprocess, sys, time, traceback
from playwright.sync_api import sync_playwright, expect
H = os.path.dirname(os.path.abspath(__file__)); B = 'https://10.77.0.11:8443'; SHOTS = sys.argv[1] if len(sys.argv) > 1 else ''
AXE = open(H + '/../web/node_modules/axe-core/axe.min.js').read(); PW = 'correct-horse-battery'
PAGES = ['/', '/cluster', '/nodes', '/nodes/{n}', '/queries', '/sync', '/sync?tab=review', '/sync?tab=nodes', '/sync?tab=coverage', '/policies', '/records', '/records?tab=records', '/filtering', '/filtering?tab=allowlists', '/filtering?tab=rules', '/filtering?tab=services', '/filtering?tab=safety', '/filtering?tab=policy', '/filtering?tab=test', '/clients', '/clients?tab=seen', '/security', '/resolvers', '/vips', '/diagnostics', '/history', '/history?tab=events', '/history?tab=audit', '/backups', '/updates', '/settings', '/settings?tab=security', '/settings?tab=notify', '/settings?tab=users', '/settings?tab=sessions', '/settings?tab=account']
res = []; errs = []
def dig(n, t='A'): return subprocess.run(['docker', 'exec', 'infra', 'dig', '+short', '+time=2', '+tries=1', '@10.77.0.13', n, t], capture_output=True, text=True).stdout.strip()
def until(f, t=30):
    e = time.time() + t
    while time.time() < e:
        if f(): return True
        time.sleep(.5)
    raise AssertionError('timed out')
def run(name, f):
    t = time.time(); errs.clear()
    try: d = f() or ''; assert not errs, errs[:3]; ok = True
    except Exception as e: ok = False; d = f'{type(e).__name__}: {str(e)[:900]}'
    res.append((name, ok, d)); print(('PASS ' if ok else 'FAIL ') + f'{name} ({time.time() - t:.0f}s) {d}', flush=True)
with sync_playwright() as p:
    b = p.chromium.launch()
    def ctx(w=1440, theme='light', state=None):
        c = b.new_context(ignore_https_errors=True, viewport={'width': w, 'height': 900}, color_scheme=theme, storage_state=state); g = c.new_page()
        g.on('pageerror', lambda e: errs.append('script: ' + str(e)[:300])); g.on('console', lambda m: m.type == 'error' and 'status of 4' not in m.text and errs.append('console: ' + m.text[:300])); g.on('request', lambda r: not r.url.startswith((B, 'data:', 'blob:')) and errs.append('outside request: ' + r.url)); return c, g
    c, g = ctx()
    def login():
        g.goto(B); g.fill('input[autocomplete=username]', 'admin'); g.fill('input[type=password]', 'wrong'); g.click('button[type=submit]'); expect(g.get_by_role('alert')).to_contain_text('not correct'); g.fill('input[type=password]', PW); g.keyboard.press('Enter'); expect(g.get_by_role('heading', name='Overview')).to_be_visible()
    run('Sign in, with a wrong password first', login); state = c.storage_state(); node = g.evaluate("fetch('/api/v1/nodes').then(r=>r.json()).then(n=>n[1].id)"); pages = [x.replace('{n}', node) for x in PAGES]
    def seed():
        for a_, n in (('10.77.0.102/24', 'First DNS'), ('10.77.0.103/24', 'Second DNS')):
            g.goto(B + '/vips')
            if g.get_by_text(a_.split('/')[0]).count() or g.get_by_role('button', name='Move here').count() > 3: continue
            g.get_by_role('button', name='Add address').click(); d = g.get_by_role('dialog'); d.get_by_label('Address', exact=False).first.fill(a_); d.get_by_label('Name').fill(n); d.get_by_role('button', name='Save').click(); expect(g.get_by_role('dialog')).to_have_count(0, timeout=60000)
        for n, a_ in (('nas.home.arpa', '192.168.0.10'), ('printer.home.arpa', '192.168.0.11'), ('*.lab.home.arpa', '192.168.0.12')):
            g.goto(B + '/records'); g.get_by_role('button', name='Add rewrite').click(); d = g.get_by_role('dialog'); d.get_by_label('Domain').fill(n); d.get_by_label('Answer').fill(a_); d.get_by_role('button', name='Save').click(); expect(g.get_by_role('dialog')).to_have_count(0)
        for i in range(60): dig(('example.com', 'nas.home.arpa', 'a.wild.example.com', 'b.wild.example.com')[i % 4])
    run('Create virtual addresses and records', seed)
    def sweep(w, theme):
        def f():
            k, q = ctx(w, theme, state); bad = []
            for i, x in enumerate(pages):
                q.goto(B + x); q.wait_for_selector('main h1'); q.wait_for_timeout(900)
                if q.locator('.skeleton').count(): expect(q.locator('.skeleton')).to_have_count(0, timeout=20000)
                o = q.evaluate('document.documentElement.scrollWidth-innerWidth')
                if o > 0: bad.append(f'{x} overflows by {o}px')
                if q.locator('text=There is no page at this address').count(): bad.append(x + ' missing')
                q.evaluate(AXE); v = q.evaluate("axe.run(document,{runOnly:['wcag2a','wcag2aa','wcag21a','wcag21aa','wcag22aa']}).then(r=>r.violations.map(v=>v.id+' ×'+v.nodes.length+' '+v.nodes[0].target+' '+(v.nodes[0].any[0]?.message||'').slice(0,120)))")
                bad += [f'{x}: {y}' for y in v]
                if SHOTS: q.screenshot(path=f'{SHOTS}/{theme}-{w}-{i:02d}.png', full_page='queries' not in x)
            k.close(); assert not bad, '\n   '.join([f'{len(bad)} problems'] + bad[:25]); return f'{len(pages)} views'
        return f
    for w, t in ((1440, 'light'), (1440, 'dark'), (360, 'light')): run(f'Every page, {t}, {w} px wide: no errors, no overflow, WCAG 2.2 AA', sweep(w, t))
    def keys():
        g.goto(B); g.wait_for_selector('main h1'); g.wait_for_timeout(500); g.keyboard.press('Tab'); assert g.evaluate('document.activeElement.textContent') == 'Skip to content'; g.keyboard.press('Enter'); assert g.evaluate("document.activeElement.id") == 'main'
        g.keyboard.press('Control+k'); g.keyboard.type('virtual'); g.keyboard.press('Enter'); expect(g.get_by_role('heading', name='Virtual IPs')).to_be_visible(); g.goto(B + '/filtering'); g.get_by_role('tab', name='Blocklists').focus(); g.keyboard.press('ArrowRight'); expect(g.get_by_role('tab', name='Allowlists')).to_be_focused(); o = g.evaluate("getComputedStyle(document.activeElement).outlineStyle"); assert o != 'none'
    run('Keyboard: skip link, command palette, tabs, visible focus', keys)
    def rec():
        g.goto(B + '/records'); g.get_by_role('button', name='Add rewrite').click(); d = g.get_by_role('dialog'); d.get_by_label('Domain').fill('bad name'); d.get_by_label('Answer').fill('1.2.3.4'); d.get_by_role('button', name='Save').click(); expect(d.get_by_role('alert')).to_contain_text('not a valid domain'); d.get_by_label('Domain').fill('ui.lan'); d.get_by_role('button', name='Save').click(); expect(g.get_by_role('cell', name='ui.lan', exact=True)).to_be_visible(); until(lambda: dig('ui.lan') == '1.2.3.4')
        g.get_by_role('button', name='Edit ui.lan').click(); g.get_by_role('dialog').get_by_label('Answer').fill('1.2.3.5'); g.get_by_role('dialog').get_by_role('button', name='Save').click(); until(lambda: dig('ui.lan') == '1.2.3.5'); g.get_by_role('button', name='Delete ui.lan').click(); g.get_by_role('dialog').get_by_role('button', name='Delete').click(); until(lambda: dig('ui.lan') == '')
    run('Records: invalid input, add, edit, delete, effective in DNS', rec)
    def rules():
        g.goto(B + '/filtering?tab=rules'); t = g.get_by_label('Rules', exact=True); old = t.input_value(); t.fill(old + '\n||ui-blocked.example.com^'); g.get_by_role('button', name='Save for this policy').click(); until(lambda: dig('ui-blocked.example.com') == '0.0.0.0'); g.goto(B + '/filtering?tab=test'); g.get_by_label('Domain').fill('ui-blocked.example.com'); g.get_by_role('button', name='Test', exact=True).click(); expect(g.get_by_text('Blocked', exact=True)).to_be_visible()
        g.goto(B + '/filtering'); g.get_by_role('button', name='Choose from presets').click(); d = g.get_by_role('dialog'); d.get_by_label('HaGeZi Multi Ultimate').check(); expect(d.get_by_text('will break some sites')).to_be_visible(); d.get_by_role('button', name='Cancel').click()
    run('Filtering: rules, domain test, preset warning', rules)
    def live():
        g.goto(B + '/queries'); expect(g.get_by_text(re.compile('Following 4 of 4'))).to_be_visible(timeout=15000); dig('ui-live-1.wild.example.com'); r = g.get_by_role('button', name='ui-live-1.wild.example.com'); expect(r.first).to_be_visible(timeout=15000); g.get_by_role('button', name='Pause').click(); dig('ui-live-2.wild.example.com'); expect(g.get_by_role('button', name=re.compile('Resume, '))).to_be_visible(timeout=15000); assert g.get_by_role('button', name='ui-live-2.wild.example.com').count() == 0; g.get_by_role('button', name=re.compile('Resume')).click(); expect(g.get_by_role('button', name='ui-live-2.wild.example.com').first).to_be_visible(); r.first.click(); expect(g.get_by_role('dialog').get_by_text('No rule matched')).to_be_visible(); g.keyboard.press('Escape'); expect(g.get_by_role('dialog')).to_have_count(0)
        with g.expect_download() as dl: g.get_by_role('button', name='Export CSV').click()
        assert 'ui-live-1' in open(dl.value.path()).read()
    run('Live queries: stream, pause, resume, details, export', live)
    def tx():
        g.goto(B + '/sync'); g.locator('tbody button').first.click(); d = g.get_by_role('dialog'); expect(d.get_by_text('Read back and compared')).to_be_visible(); s = d.locator('details').filter(has_text='/control/').first; s.locator('summary').click(); expect(s.get_by_text('Sent')).to_be_visible(); assert s.locator('.jk').count() > 0, 'no syntax highlighting'; expect(d.get_by_text('Requested by the cluster').first).to_be_attached()
    run('Synchronization: steps, sent and received JSON, side-by-side difference', tx)
    def vip():
        g.goto(B + '/vips'); m = g.get_by_role('button', name='Move here'); expect(m.first).to_be_visible(); assert m.count() >= 2; m.first.click(); expect(g.get_by_text(re.compile('Moved in'))).to_be_visible(timeout=40000)
    run('Virtual IPs: controlled move', vip)
    def diag():
        g.goto(B + '/diagnostics'); g.get_by_role('button', name='Check every node').click(); expect(g.get_by_text('Every check that could run has passed')).to_be_visible(timeout=90000); g.get_by_label('Name', exact=True).fill('iana.org'); g.get_by_role('button', name='Look up').click(); expect(g.get_by_text('DNSSEC validated')).to_have_count(4, timeout=20000)
        with g.expect_download() as dl: g.get_by_role('link', name='Download diagnostic bundle').click()
        assert os.path.getsize(dl.value.path()) > 2000
    run('Diagnostics: all checks pass on all nodes, lookup, bundle', diag)
    def node_():
        g.goto(B + '/nodes/' + node)
        for t in ('Load over time', 'Local settings', 'AdGuard Home', 'Synchronization', 'Logs', 'State'): g.get_by_role('tab', name=t).click(); g.wait_for_timeout(700)
        g.get_by_role('tab', name='AdGuard Home').click(); g.get_by_role('button', name='Show login').click(); expect(g.get_by_role('main').get_by_text('Password', exact=True).first).to_be_visible(); g.get_by_role('button', name='Maintenance').click(); g.get_by_role('dialog').get_by_role('button', name='Start maintenance').click(); expect(g.get_by_text('This node is in maintenance mode')).to_be_visible(); g.get_by_role('button', name='Return to service').click(); g.get_by_role('dialog').get_by_role('button', name='Return to service').click(); expect(g.get_by_text('This node is in maintenance mode')).to_have_count(0)
    run('Node page: every tab, login, maintenance', node_)
    def backup():
        g.goto(B + '/backups'); g.get_by_role('button', name='Create backup').click(); g.get_by_role('dialog').get_by_role('button', name='Create', exact=True).click(); expect(g.get_by_text('Backup created and verified')).to_be_visible(timeout=20000); g.get_by_role('button', name='Restore', exact=True).first.click(); g.get_by_role('dialog').get_by_role('button', name=re.compile('Compare')).click(); expect(g.get_by_text('The DNS configuration is the same as now')).to_be_visible()
    run('Backups: create, compare', backup)
    def users():
        g.goto(B + '/settings?tab=users'); g.get_by_role('button', name='Add user').click(); d = g.get_by_role('dialog'); d.get_by_label('Name').fill('ui-viewer'); d.get_by_label('Password').fill('viewer-password-1'); d.get_by_role('button', name='Save user').click(); expect(g.get_by_role('cell', name='ui-viewer')).to_be_visible(); k, q = ctx(); q.goto(B); q.fill('input[autocomplete=username]', 'ui-viewer'); q.fill('input[type=password]', 'viewer-password-1'); q.keyboard.press('Enter'); q.wait_for_selector('main h1'); q.goto(B + '/records'); q.wait_for_timeout(1200); assert q.get_by_role('button', name='Add rewrite').count() == 0
        for x in pages: q.goto(B + x); q.wait_for_selector('main h1'); q.wait_for_timeout(250)
        g.get_by_role('row', name=re.compile('ui-viewer')).get_by_role('button', name='Delete').click(); g.get_by_role('dialog').get_by_role('button', name='Delete').click(); expect(g.get_by_role('cell', name='ui-viewer')).to_have_count(0); q.reload(); expect(q.get_by_role('button', name='Sign in')).to_be_visible(); k.close()
    run('Users: viewer sees every page without change buttons, deletion ends the session', users)
    def mfa():
        import base64, hashlib, hmac, struct
        def code(s, off=0): x = hmac.new(base64.b32decode(s + '=' * (-len(s) % 8)), struct.pack('>Q', int(time.time() / 30) + off), hashlib.sha1).digest(); o = x[19] & 15; return f"{(struct.unpack('>I', x[o:o + 4])[0] & 0x7fffffff) % 1000000:06d}"
        g.goto(B + '/settings?tab=account'); g.get_by_role('button', name='Set up').click(); s = g.locator('p.mono.select-all').inner_text(); g.get_by_label('Code shown by the app').fill(code(s)); g.get_by_role('button', name='Turn on').click(); expect(g.get_by_text('Two-step sign-in is on')).to_be_visible(); rc = g.locator('pre').inner_text().split('\n')[0]
        k, q = ctx(); q.goto(B); q.fill('input[autocomplete=username]', 'admin'); q.fill('input[type=password]', PW); q.keyboard.press('Enter'); c1 = q.get_by_label(re.compile('Code from')); c1.fill('000000'); q.keyboard.press('Enter'); expect(q.get_by_role('alert')).to_contain_text('not correct'); c1.fill(rc); q.keyboard.press('Enter'); expect(q.get_by_role('heading', name='Overview')).to_be_visible(); k.close(); g.get_by_role('button', name='I have stored them').click(); g.get_by_role('main').get_by_label('Password', exact=True).fill(PW); g.get_by_role('button', name='Turn off').click(); expect(g.get_by_text('Two-step sign-in is off')).to_be_visible()
    run('Two-step sign-in: set up, wrong code, recovery code, turn off', mfa)
    def states():
        subprocess.run('docker stop -t 2 n4', shell=True, stdout=subprocess.DEVNULL)
        try: g.goto(B); expect(g.get_by_text('Offline').first).to_be_visible(timeout=45000); g.goto(B + '/queries'); expect(g.get_by_text('No answer from n4')).to_be_visible(timeout=20000); g.goto(B + '/resolvers'); expect(g.get_by_text('Offline, no current data')).to_be_visible()
        finally: subprocess.run('docker start n4', shell=True, stdout=subprocess.DEVNULL)
        g.goto(B); subprocess.run('docker exec n1 systemctl stop adguard-cluster-manager', shell=True); expect(g.get_by_text('Reconnecting to this node')).to_be_visible(timeout=45000); subprocess.run('docker exec n1 systemctl start adguard-cluster-manager', shell=True); expect(g.get_by_text('Reconnecting to this node')).to_have_count(0, timeout=45000); expect(g.locator('header').get_by_text('online')).to_be_visible(timeout=45000); errs.clear(); g.goto(B + '/nonsense'); expect(g.get_by_text('There is no page at this address')).to_be_visible()
    run('Offline node, unreachable manager and unknown page', states)
    b.close()
os.makedirs(H + '/results', exist_ok=True)
with open(H + '/results/interface.md', 'w') as o:
    o.write(f"# Interface tests\n\n{time.strftime('%Y-%m-%d %H:%M %Z')}, Chromium, four-node lab cluster. {sum(r[1] for r in res)} of {len(res)} passed.\n\n| Test | Result | |\n|---|---|---|\n" + ''.join(f"| {n} | {'Passed' if k else '**Failed**'} | {str(d).split(chr(10))[0][:200].replace('|', '/')} |\n" for n, k, d in res))
print(f'{sum(r[1] for r in res)}/{len(res)} passed'); sys.exit(not all(r[1] for r in res))
