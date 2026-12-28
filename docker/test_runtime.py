import json, subprocess, os, sys, tempfile, pathlib, importlib.util
from unittest.mock import patch
from pathlib import Path

# Keep release-source worktrees clean when loading local Python modules.
sys.dont_write_bytecode = True
for p in ['docker/supervisor.py','docker/lease.py','internal/server/service_network.py']:
 compile(Path(p).read_text(),p,'exec')
def load(path):
 spec=importlib.util.spec_from_file_location('module',path)
 mod=importlib.util.module_from_spec(spec)
 spec.loader.exec_module(mod)
 return mod
with tempfile.TemporaryDirectory() as t:
 p=Path(t)
 s=load('docker/supervisor.py')
 s.units=p;s.state=p
 assert 'not-found' in s.control('show','AdGuardHome')
 s.unit('AdGuardHome').write_text('ExecStart=/usr/bin/bash')
 try:s.control('start','AdGuardHome')
 except ValueError:pass
 else:raise AssertionError()
 s.control('enable','AdGuardHome')
 assert (p/'AdGuardHome.enabled').exists()
 s.control('disable','AdGuardHome')
 assert not (p/'AdGuardHome.enabled').exists()
 for a in ('start','restart','enable'):
  try:s.control(a,'ssh')
  except ValueError:pass
  else:raise AssertionError()
 src=Path('docker/lease.py').read_text().replace('/state/',t+'/').replace('/run/',t+'/').replace('/etc/resolv.conf',t+'/resolv.conf')
 with patch.dict(os.environ,{'ip':'192.0.2.12','subnet':'255.255.240.0','router':'192.0.2.1','dns':'192.0.2.3'}),patch('subprocess.run') as r,patch.object(sys,'argv',['hook','bound']):
  exec(src,{})
  assert '192.0.2.12/20' in r.call_args_list[0].args[0]
  assert (p/'agcm-bound').exists()
  sys.argv[1]='renew'
  exec(src,{})
  os.environ['ip']='192.0.2.13'
  try:exec(src,{})
  except SystemExit:pass
  else:raise AssertionError()
  assert not (p/'agcm-bound').exists()
print('Supervisor allowlist and mocked DHCP bind, renewal and changed lease checks passed')
