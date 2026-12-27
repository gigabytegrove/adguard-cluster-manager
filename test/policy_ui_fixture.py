#!/usr/bin/env python3
"""Browser check of the built policy UI using a local, explicitly simulated API.

This does not qualify a live DNS/VRRP cluster. Run after npm run build.
"""
import json
from pathlib import Path
from playwright.sync_api import sync_playwright, expect

DIST = Path(__file__).resolve().parents[1] / 'web/dist'
ORIGIN = 'http://agcm-fixture.local'
policies = [
    dict(id='default', name='Home', revision=4, nodes=['a'], vips=[]),
    dict(id='kids', name='Kids', revision=2, nodes=['b'], vips=[]),
]
nodes = [
    dict(id='a', name='DNS 1', policyId='default', clusterAddr='192.168.0.11:8444', vipCapable=True, online=False, role='voter', version='1.1.0'),
    dict(id='b', name='DNS 5', policyId='kids', clusterAddr='172.23.0.11:8444', vipCapable=True, online=False, role='nonvoter', version='1.1.0'),
]
requests = []
errors = []

def fixture(route):
    req = route.request
    path = req.url.removeprefix(ORIGIN).split('?', 1)[0]
    if not path.startswith('/api/v1'):
        name = path.lstrip('/')
        file = DIST / name
        if not file.is_file():
            file = DIST / 'index.html'
        route.fulfill(path=str(file))
        return
    endpoint = path.removeprefix('/api/v1')
    selected = req.headers.get('x-agcm-policy', 'default')
    requests.append((req.method, endpoint, selected))
    body = req.post_data_json if req.method in ('POST', 'PATCH', 'PUT') else None
    data = {}
    if endpoint == '/setup/status':
        data = {'needed': False}
    elif endpoint == '/auth/me':
        data = dict(user='admin', role='admin', csrf='fixture', version='1.1.0', self='a', session='s')
    elif endpoint == '/cluster':
        data = {'cluster': dict(id='fixture', name='Home DNS', writable=True, votersOnline=1, voters=1, revision=4), 'nodes': nodes}
    elif endpoint == '/nodes':
        data = nodes
    elif endpoint == '/policies':
        if req.method == 'POST':
            new = dict(id='new-policy', name=body['name'], revision=1, nodes=[], vips=[])
            policies.append(new)
            data = {'id': new['id']}
        else:
            data = {'ready': True, 'policies': policies}
    elif endpoint.startswith('/policies/'):
        if req.method == 'PATCH':
            next(p for p in policies if p['id'] == endpoint.split('/')[-1])['name'] = body['name']
        elif req.method == 'DELETE':
            policies[:] = [p for p in policies if p['id'] != endpoint.split('/')[-1]]
        data = {'ok': True}
    elif endpoint == '/config':
        p = next(p for p in policies if p['id'] == selected)
        data = dict(policyId=selected, policyName=p['name'], revision=p['revision'], sections={}, pending={}, overrides={}, status={}, titles={})
    elif endpoint == '/vips':
        data = dict(nodes=nodes, networks={}, vips=[], events={'items': [], 'missing': []})
    elif endpoint == '/enroll-tokens':
        data = [] if req.method == 'GET' else dict(token='AGCM1.fixture', id='token', expiresAt='2030-01-01T00:00:00Z')
    elif endpoint == '/filters':
        data = {'nodes': [], 'presets': []}
    elif endpoint == '/filters/catalog':
        data = {'lists': []}
    elif endpoint == '/events/stream':
        route.fulfill(status=200, content_type='text/event-stream', body=': fixture\n\n')
        return
    route.fulfill(status=200, content_type='application/json', body=json.dumps(data))

with sync_playwright() as pw:
    browser = pw.chromium.launch(args=['--no-sandbox'])
    page = browser.new_page(viewport={'width': 1440, 'height': 900})
    page.route(ORIGIN + '/**', fixture)
    page.on('pageerror', lambda err: errors.append(str(err)))
    page.goto(ORIGIN + '/policies')
    expect(page.get_by_role('heading', name='DNS policies')).to_be_visible()
    expect(page.get_by_role('heading', name='Kids', exact=True)).to_be_visible()
    page.get_by_role('button', name='Create policy').click()
    page.get_by_label('Policy name').fill('Guest DNS')
    page.get_by_role('dialog').get_by_role('button', name='Save').click()
    expect(page.get_by_role('heading', name='Guest DNS')).to_be_visible()
    page.get_by_role('button', name='Rename').last.click()
    page.get_by_label('Policy name').fill('Guest internet')
    page.get_by_role('dialog').get_by_role('button', name='Save').click()
    expect(page.get_by_role('heading', name='Guest internet')).to_be_visible()
    page.get_by_role('button', name='Delete', exact=True).last.click()
    page.get_by_role('dialog').get_by_role('button', name='Delete policy').click()
    expect(page.get_by_role('heading', name='Guest internet')).to_have_count(0)
    page.get_by_role('button', name='Edit DNS settings').nth(1).click()
    expect(page.locator('#active-policy')).to_have_value('kids')
    assert ('GET', '/config', 'kids') in requests, requests
    page.goto(ORIGIN + '/nodes')
    page.get_by_role('button', name='Add node').click()
    page.get_by_label('DNS policy').select_option('new')
    page.get_by_label('New policy name').fill('Adopted DNS')
    page.get_by_role('button', name='Create token').click()
    expect(page.get_by_text('AGCM1.fixture')).to_be_visible()
    page.goto(ORIGIN + '/vips')
    page.get_by_role('button', name='Add address').click()
    expect(page.get_by_role('dialog').get_by_label('DNS policy')).to_have_value('kids')
    page.get_by_role('dialog').get_by_label('DNS policy').select_option('default')
    expect(page.get_by_role('dialog').get_by_text('DNS 1', exact=True)).to_be_visible()
    expect(page.get_by_role('dialog').get_by_text('DNS 5', exact=True)).to_have_count(0)
    page.goto(ORIGIN + '/policies')
    page.set_viewport_size({'width':360,'height':800})
    expect(page.get_by_role('heading', name='DNS policies')).to_be_visible()
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), 'policy page overflows at 360px'
    assert not errors, errors
    browser.close()
print('PASS: policy list, create, rename, delete, scoped selection, enrollment, VIP policy options, 360px layout (simulated API)')
