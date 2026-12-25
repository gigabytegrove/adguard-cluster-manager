#!/usr/bin/env python3
"""Writes THIRD_PARTY_NOTICES.md and a CycloneDX SBOM from what is really compiled in."""
import datetime, glob, hashlib, json, os, re, subprocess, sys, uuid
R = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..'); os.chdir(R)
def go(*a, **e): return subprocess.run(['go', *a], capture_output=True, text=True, check=True, env={**os.environ, **e}).stdout
mods = {}
for goos in ('linux', 'windows'):
    for l in go('list', '-deps', '-f', '{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}', './cmd/...', GOOS=goos).split('\n'):
        if l.strip(): p, v, d = l.split('\t'); mods[p] = (v, d)
def kind(t):
    t = re.sub(r'\s+', ' ', t)
    if 'Mozilla Public License' in t: return 'MPL-2.0'
    if 'Apache License' in t: return 'Apache-2.0'
    if 'Permission is hereby granted, free of charge' in t: return 'MIT'
    if 'This software is provided .as-is.' in t or "provided 'as-is'" in t: return 'Zlib'
    if 'SIL OPEN FONT LICENSE' in t.upper(): return 'OFL-1.1'
    if 'Permission to use, copy, modify' in t: return 'ISC'
    if 'Redistribution and use' in t: return 'BSD-3-Clause' if 'Neither the name' in t or 'names of its contributors' in t or 'name of the' in t else 'BSD-2-Clause'
    return 'see text'
items = []
for p, (v, d) in sorted(mods.items()):
    f = sorted(x for x in glob.glob(d + '/*') if re.match(r'(LICEN[SC]E|COPYING|NOTICE)', os.path.basename(x).upper()) and os.path.isfile(x))
    txt = '\n\n'.join(open(x, errors='replace').read().strip() for x in f)
    if not txt: sys.exit(f'no licence text found for {p}')
    items.append((p, v, kind(txt), txt, f'pkg:golang/{p}@{v}'))
gr = go('env', 'GOROOT').strip(); items.append(('Go standard library', go('env', 'GOVERSION').strip(), 'BSD-3-Clause', open(gr + '/LICENSE').read().strip(), 'pkg:golang/std@' + go('env', 'GOVERSION').strip()[2:]))
for n in json.load(open('web/package.json'))['dependencies']:
    d = 'web/node_modules/' + n; j = json.load(open(d + '/package.json')); f = [x for x in glob.glob(d + '/*') if 'LICEN' in x.upper()]
    txt = open(f[0]).read().strip() if f else f"Licence: {j.get('license')}. Source: {j.get('homepage') or j.get('repository')}"
    items.append((n, j['version'], j.get('license') or kind(txt), txt, f"pkg:npm/{n.replace('@', '%40')}@{j['version']}"))
with open('THIRD_PARTY_NOTICES.md', 'w') as o:
    o.write('# Third-party notices\n\nAdGuard Cluster Manager is MIT licensed. It contains the components below. Source code for every component, including those under the Mozilla Public License 2.0, is available unmodified at the module path and version shown.\n\nAdGuard Home (GPL-3.0), Unbound (BSD-3-Clause) and Keepalived (GPL-2.0) are separate programs. Setup installs their official, unmodified releases; they are not part of this software. The root hints file comes from InterNIC.\n\n| Component | Version | Licence |\n|---|---|---|\n')
    for i in items: o.write(f'| {i[0]} | {i[1]} | {i[2]} |\n')
    seen = {}
    for i in items: seen.setdefault(hashlib.sha256(i[3].encode()).hexdigest(), []).append(i)
    for g in seen.values(): o.write('\n## ' + ', '.join(i[0] for i in g) + '\n\n```\n' + g[0][3].replace('```', "'''") + '\n```\n')
ver = os.environ.get('VERSION') or open('VERSION').read().strip(); ts = int(os.environ.get('SOURCE_DATE_EPOCH') or 0)
os.makedirs('build', exist_ok=True)
json.dump({'bomFormat': 'CycloneDX', 'specVersion': '1.5', 'serialNumber': 'urn:uuid:' + str(uuid.uuid5(uuid.NAMESPACE_URL, 'agcm/' + ver)), 'version': 1,
    'metadata': {'timestamp': datetime.datetime.fromtimestamp(ts, datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ'), 'component': {'type': 'application', 'name': 'adguard-cluster-manager', 'version': ver, 'licenses': [{'license': {'id': 'MIT'}}]}},
    'components': [{'type': 'library', 'name': i[0], 'version': i[1], 'purl': i[4], 'licenses': [{'license': {'id' if i[2] != 'see text' else 'name': i[2]}}]} for i in items]}, open('build/sbom.cdx.json', 'w'), indent=1)
from collections import Counter; print(len(items), 'components', dict(Counter(i[2] for i in items)))
