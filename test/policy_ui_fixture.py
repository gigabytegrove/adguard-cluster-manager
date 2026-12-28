#!/usr/bin/env python3
"""Browser check of the built policy UI using a local, explicitly simulated API.

This does not qualify a live DNS/VRRP cluster. Run after npm run build.
"""
import json
import os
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
mode = {'ready': True, 'role': 'admin'}
assignments = []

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
        data = dict(user='admin', role=mode['role'], csrf='fixture', version='1.1.3', self='a', session='s')
    elif endpoint == '/cluster':
        data = {'cluster': dict(id='fixture', name='Home DNS', writable=True, votersOnline=1, voters=1, revision=4), 'nodes': nodes}
    elif endpoint == '/nodes':
        data = nodes
    elif endpoint.startswith('/nodes/') and endpoint.endswith('/policy'):
        node = next(n for n in nodes if n['id'] == endpoint.split('/')[2])
        assert req.method == 'POST'
        assert body['confirm'] is True
        assert node.get('maintenance')
        assert node['online']
        assert mode['ready']
        destination = next(p for p in policies if p['id'] == body['policyId'])
        for p in policies:
            if node['id'] in p['nodes']:
                p['nodes'].remove(node['id'])
        destination['nodes'].append(node['id'])
        node['policyId'] = destination['id']
        assignments.append(body)
        data = {'ok': True}
    elif endpoint == '/policies':
        if req.method == 'POST':
            new = dict(id='new-policy', name=body['name'], revision=1, nodes=[], vips=[])
            policies.append(new)
            data = {'id': new['id']}
        else:
            data = {'ready': mode['ready'], 'policies': policies}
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
    browser = pw.chromium.launch(
        executable_path=os.environ.get('AGCM_CHROME') or None,
        args=['--no-sandbox'],
    )
    page = browser.new_page(viewport={'width': 1440, 'height': 900})
    page.route(ORIGIN + '/**', fixture)
    page.on('pageerror', lambda err: errors.append(str(err)))
    page.goto(ORIGIN + '/policies')
    expect(page.get_by_role('navigation', name='Main').get_by_role(
        'link', name='DNS Policies', exact=True
    )).to_be_visible()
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
    # Existing-node assignment must not be available while the node
    # is offline or has not entered maintenance.
    kids = page.locator('section').filter(has=page.get_by_role(
        'heading', name='Kids', exact=True
    ))
    kids.get_by_role('button', name='Assign existing node').click()
    dialog = page.get_by_role('dialog')
    dialog.get_by_label('Select existing node').select_option('a')
    expect(dialog.get_by_role('button', name='Apply policy')).to_be_disabled()
    expect(dialog.get_by_text('Maintenance mode is required')).to_be_visible()
    assert not assignments
    dialog.get_by_role('button', name='Cancel').click()

    # Simulate the administrator completing the existing operational
    # prerequisites on the source node.
    nodes[0]['online'] = True
    nodes[0]['maintenance'] = True

    page.reload()
    kids = page.locator('section').filter(has=page.get_by_role(
        'heading', name='Kids', exact=True
    ))
    kids.get_by_role('button', name='Assign existing node').click()
    dialog = page.get_by_role('dialog')
    dialog.get_by_label('Select existing node').select_option('a')
    expect(dialog.get_by_role('button', name='Apply policy')).to_be_disabled()
    dialog.get_by_label(
        "I understand that this replaces the node's managed DNS configuration."
    ).check()
    dialog.get_by_role('button', name='Apply policy').click()
    expect(page.get_by_role('dialog')).to_have_count(0)
    expect(kids.get_by_role('link', name='DNS 1', exact=True)).to_be_visible()
    assert assignments == [{'policyId': 'kids', 'confirm': True}], assignments

    # Restore the fixture topology for the existing enrollment/VIP checks.
    nodes[0]['online'] = False
    nodes[0]['maintenance'] = False
    nodes[0]['policyId'] = 'default'
    policies[0]['nodes'] = ['a']
    policies[1]['nodes'] = ['b']

    page.reload()
    kids = page.locator('section').filter(has=page.get_by_role(
        'heading', name='Kids', exact=True
    ))
    kids.get_by_role('button', name='Add new node').click()
    dialog = page.get_by_role('dialog')
    expect(dialog.get_by_label('DNS policy')).to_have_value('kids')
    dialog.get_by_role('button', name='Close', exact=True).last.click()
    expect(page.get_by_role('dialog')).to_have_count(0)

    kids.get_by_role('button', name='Duplicate').click()
    dialog = page.get_by_role('dialog')
    expect(dialog.get_by_label('Policy name')).to_have_value('Kids copy')
    expect(dialog.get_by_label('Start with a copy of')).to_have_value('kids')
    dialog.get_by_role('button', name='Cancel').click()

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
    # The route and its navigation remain discoverable during an
    # incompatible-version rollout.
    mode['ready'] = False
    page.reload()
    expect(page.get_by_role('button', name='Create policy')).to_be_disabled()
    expect(page.get_by_text(
        'Additional policies require compatible cluster members'
    )).to_be_visible()
    expect(page.get_by_role('navigation', name='Main').get_by_role(
        'link', name='DNS Policies', exact=True
    )).to_be_visible()

    # Viewers can inspect policy membership without mutation controls.
    mode['ready'] = True
    mode['role'] = 'viewer'
    page.reload()
    expect(page.get_by_role('heading', name='DNS policies')).to_be_visible()
    expect(page.get_by_role('button', name='Create policy')).to_have_count(0)
    expect(page.get_by_role('button', name='Assign existing node')).to_have_count(0)

    mode['role'] = 'admin'
    page.reload()
    page.set_viewport_size({'width':360,'height':800})
    expect(page.get_by_role('heading', name='DNS policies')).to_be_visible()
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), 'policy page overflows at 360px'
    page.get_by_role('button', name='Menu', exact=True).click()
    expect(page.get_by_role('navigation', name='Main').get_by_role(
        'link', name='DNS Policies', exact=True
    )).to_be_visible()
    assert not errors, errors
    browser.close()
print('PASS: policy list, create, rename, delete, scoped selection, enrollment, VIP policy options, 360px layout (simulated API)')
