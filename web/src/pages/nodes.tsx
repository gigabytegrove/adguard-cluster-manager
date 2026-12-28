import { useEffect, useState } from 'preact/hooks'
import { ago, Any, api, bytes, can, go, ms, num, pct, span, useApi, useLocation, when } from '../lib'
import { Button, Chart, Check, confirmThen, Copy, Data, Dialog, Empty, Facts, Input, Link, Notice, Page, Problem, Section, Select, State, Tabs, toast, useAction } from '../ui'
import { NodeNetworks } from './networks'
import { SyncTable } from './sync'
import { Meter, nodeHealth, syncWords } from './shared'

export function Nodes() {
  const q = useApi<Any[]>('/nodes', ['cluster', 'status', 'sync', 'vip'], 15000)
  const [add, setAdd] = useState(false)
  const [migrate, setMigrate] = useState(false)
  const status=useApi<Any>("/setup/status",["cluster","sync"],10000)
  const policies=useApi<Any>('/policies',['config','cluster'])
  return <Page title="Nodes" about="Each node runs its own AdGuard Home and resolver." actions={<><Link to="/policies" class="btn">DNS Policies</Link>{can('admin') && <><Button onClick={() => setMigrate(true)}>Migrate cluster</Button>{status.data?.recoveryRequired && status.data?.verifiedMember && <Button onClick={() => confirmThen({title:'Complete interrupted enrollment?',body:'Verifies the saved cluster and policy, current synchronization and DNS before clearing recovery status.',action:'Verify enrollment',run:async()=>{await api('POST','/setup/recover',{});await status.reload();toast('Enrollment verified')}})}>Verify enrollment</Button>}<Button kind="primary" onClick={() => setAdd(true)}>Add node</Button></>}</>}>
    <Data q={q} skeleton="table">{d => <div class="panel overflow-x-auto"><table class="tbl"><thead><tr><th>Node</th><th>State</th><th>Role</th><th>Configuration</th><th class="num">DNS check</th><th class="num">Requests</th><th class="num">CPU</th><th class="num">Memory</th><th>Version</th></tr></thead><tbody>
      {d.map(n => { const l = n.live, [t, w] = nodeHealth(n), s = l && syncWords[l.sync.status]; return <tr key={n.id} data-link onClick={() => go('/nodes/' + n.id)}>
        <td><Link to={'/nodes/' + n.id} class="font-semibold">{n.name}</Link><div class="hint mono">{n.clusterAddr.replace(/:\d+$/, '')}</div><div class="hint">{policies.data?.policies.find((p:Any)=>p.id===(n.policyId||'default'))?.name||'Default'}</div></td>
        <td><State t={t}>{w}</State>{!n.online && n.seenAt > 0 && <div class="hint">Last seen {ago(n.seenAt)}</div>}</td>
        <td>{n.leader ? 'Leader' : n.role === 'voter' ? 'Voter' : 'Replica'}</td>
        {n.online && l ? <><td><State t={s?.[0] ?? 'off'}>{s?.[1] ?? l.sync.status}</State><div class="hint">Revision {l.sync.revision}</div></td><td class="num">{l.agh.dnsOk ? ms(l.agh.dnsUs) : 'failing'}</td><td class="num">{l.totals ? num(l.totals.num_dns_queries) : 'no data'}</td><td class="num">{l.system.cpu.toFixed(0)}%</td><td class="num">{pct(l.system.memUsed, l.system.memTotal)}</td></>
          : <td colSpan={5} class="text-dim">No current data. {n.error}</td>}
        <td>{n.version}</td></tr> })}</tbody></table></div>}</Data>
    {add && <AddNode onClose={() => setAdd(false)} />}
    {migrate && <MigrateCluster onClose={() => setMigrate(false)} />}
  </Page>
}

function MigrateCluster({onClose}:{onClose:()=>void}) {
 const [token,setToken]=useState('')
 const [address,setAddress]=useState('')
 const [preview,setPreview]=useState<Any>(null)
 const [confirm,setConfirm]=useState('')
 const [pass,setPass]=useState('')
 const [repeat,setRepeat]=useState('')
 const [result,setResult]=useState<Any>(null)
 const act=useAction()
 const clear=()=>{setPreview(null);setConfirm('')}
 return <Dialog title="Migrate this cluster into another" wide onClose={onClose} footer={<Button disabled={act.busy} onClick={onClose}>Close</Button>}>
   {result ? <><Notice t="ok" title="Source identity retired">Encrypted backup: {result.backup}. AdGuard Home keeps its last DNS configuration.</Notice><p>Run <span class="mono">agcm setup-code</span> on this node, then open setup and use the same policy-specific token. Independent cluster creation is disabled.</p><Button kind="primary" onClick={()=>location.reload()}>Open setup</Button></> : <>
   <Notice t="warn" title="Move the last source member only">For a multi-node source cluster, migrate non-leader members using the source Nodes page first. Move clients off source virtual addresses and remove source VIPs and service networks before retiring the final member. Do not uninstall AdGuard Home.</Notice>
   <p>On the destination cluster, open Nodes → Add node, choose the existing DNS policy or create a separate policy, then generate a one-use token.</p>
   <Input label="Destination enrollment token" type="password" value={token} onChange={v=>{setToken(v.trim());clear()}} autocomplete="off"/>
   <Input label="Destination cluster address (optional)" value={address} onChange={v=>{setAddress(v);clear()}}/>
   <Button disabled={!token||act.busy} busy={act.busy} onClick={()=>void act.run(async()=>setPreview(await api('POST','/migration/preview',{token,joinAddress:address})))}>Verify destination</Button>
   {preview && <><Facts cols={1} items={ [['Source cluster ID',preview.sourceId],['Destination cluster',preview.destination.clusterName],['Destination cluster ID',preview.destination.clusterId],['DNS policy',preview.destination.policyName],['Policy ID',preview.destination.policyId],['Policy type',preview.destination.newPolicy?'New policy from adopted DNS settings':'Existing policy']] }/>
   <Input label="Encrypted backup passphrase" type="password" value={pass} onChange={setPass} autocomplete="new-password"/>
   <Input label="Repeat backup passphrase" type="password" value={repeat} onChange={setRepeat} autocomplete="new-password"/>
   <Input label="Type the source cluster ID to confirm its retirement" value={confirm} onChange={setConfirm}/>
   <Button kind="danger" disabled={confirm!==preview.sourceId||pass.length<10||pass!==repeat} busy={act.busy} onClick={()=>void act.run(async()=>setResult(await api('POST','/migration/prepare',{token,joinAddress:address,sourceId:confirm,review:preview.destination.review,passphrase:pass})))}>Back up and retire source identity</Button></>}
   <Problem text={act.error}/>
   </>}
 </Dialog>
}

export function AddNode({ onClose, initialPolicy = '' }: { onClose: () => void; initialPolicy?: string }) {
  const [f, set] = useState({ minutes: '60', role: '', policyId:initialPolicy,newPolicyName:'' })
  const policies=useApi<Any>('/policies',['config','cluster'])
  const [tok, setTok] = useState<Any>(null)
  const act = useAction()
  const list = useApi<Any[]>('/enroll-tokens', ['settings', 'cluster'])
  const used = tok && list.data?.find(t => t.id === tok.id)?.usedBy
  const available = policies.data?.policies ?? []
  const selected = available.some((p: Any) => p.id === f.policyId)
  const validPolicy = !!policies.data && !policies.error &&
    (policies.data.ready
      ? selected || (f.policyId === 'new' && !!f.newPolicyName.trim())
      : f.policyId === 'default')
  useEffect(() => {
    if (policies.data && !policies.data.ready && f.policyId !== 'default' && f.policyId !== '') {
      set(old => ({ ...old, policyId: '', newPolicyName: '' }))
    }
  }, [policies.data, f.policyId])
  return <Dialog title="Add a node" wide onClose={onClose} footer={<Button onClick={onClose}>Close</Button>}>
    {used && <Notice t="ok" title={used + ' has joined the cluster'} />}
    {!tok ? <>
      <ol class="list-decimal pl-5 grid gap-1.5 max-w-[46rem]"><li>Install this software on the other machine.</li><li>Open its setup page, choose “Join a cluster”, and paste a token from here.</li></ol>
      <div class="grid sm:grid-cols-2 gap-4"><Select label="Token stays valid for" value={f.minutes} onChange={minutes => set({ ...f, minutes })} options={[['15', '15 minutes'], ['60', '1 hour'], ['1440', '1 day'], ['10080', '7 days']]} />
        <Select label="Role" value={f.role} onChange={role => set({ ...f, role })} options={[['', 'Automatic (recommended)'], ['voter', 'Always a voter'], ['nonvoter', 'Always a replica without a vote']]} /></div>
      {policies.data?.ready&&<><Select label="DNS policy" value={f.policyId} onChange={policyId=>set({...f,policyId})} options={[[ '', 'Select DNS policy' ],...policies.data.policies.map((p:Any)=>[p.id,p.name]),['new','Adopt as a new policy']]}/>{f.policyId==='new'&&<Input label="New policy name" value={f.newPolicyName} onChange={newPolicyName=>set({...f,newPolicyName})} hint="The joining server's existing DNS configuration becomes the new policy."/>}</>}
      {policies.loading && <p role="status">Checking available DNS policies…</p>}
      {policies.error && <Problem text={policies.error}/>}
      {policies.data && !policies.data.ready && <Notice t="warn" title="Additional policies are not available yet">Only the default policy is available. Update every existing cluster member to a policy-capable version first.<Select label="DNS policy" value={f.policyId} onChange={policyId=>set({...f,policyId})} options={[[ '', 'Select DNS policy' ],['default','Default']]}/></Notice>}
      <Problem text={act.error} />
      <div><Button kind="primary" disabled={!validPolicy} busy={act.busy} onClick={() => void act.run(async () => setTok(await api('POST', '/enroll-tokens', { minutes: Number(f.minutes), role: f.role,policyId:f.policyId==='new'?'default':f.policyId,newPolicyName:f.policyId==='new'?f.newPolicyName:'' })))}>Create token</Button></div>
    </> : <>
      <p>This token works once and expires {when(tok.expiresAt)}. It is shown only now. Anyone who has it can join the cluster, so treat it like a password.</p>
      <pre class="code select-all" tabIndex={0}>{tok.token}</pre><div><Copy text={tok.token} /></div>
      <p class="hint max-w-[46rem]">The token carries this cluster's addresses and certificate fingerprint, so the new node can tell it is talking to the right cluster. For a node on another network, make sure it can reach TCP port 8444 here and that this cluster can reach port 8444 there.</p>
    </>}
    {(list.data?.length ?? 0) > 0 && <details><summary class="font-medium">Earlier tokens</summary><table class="tbl mt-2"><thead><tr><th>Created</th><th>By</th><th>State</th><th></th></tr></thead><tbody>{list.data!.slice(0, 20).map(t => { const dead = new Date(t.expiresAt) < new Date(); return <tr key={t.id}><td>{when(t.createdAt)}</td><td>{t.createdBy}</td><td>{t.usedBy ? 'Used by ' + t.usedBy : dead ? 'Expired' : 'Valid until ' + when(t.expiresAt)}</td><td>{!t.usedBy && !dead && <Button small onClick={() => void act.run(async () => { await api('DELETE', '/enroll-tokens/' + t.id); await list.reload() }, 'Token revoked')}>Revoke</Button>}</td></tr> })}</tbody></table></details>}
  </Dialog>
}

const sectionOptions = (t: Record<string, string>) => Object.entries(t).filter(([k]) => k !== 'resolver')

export function NodePage({ id }: { id: string }) {
  const q = useApi<Any[]>('/nodes', ['cluster', 'status', 'sync', 'vip'], 10000)
  const tab=useLocation().query.get('tab')||'state'
  const setTab=(t:string)=>go('/nodes/'+id+'?tab='+t,true)
  const n = q.data?.find(x => x.id === id)
  if (q.data && !n) return <Page title="Node"><Notice t="off" title="This node is not a member of the cluster"><Link to="/nodes">Back to nodes</Link></Notice></Page>
  return <Page title={n?.name ?? 'Node'} about={<Link to="/nodes">All nodes</Link>} actions={n && <Actions n={n} reload={q.reload} />}>
    <Data q={q}>{() => <>
      {!n.online && <Notice t="bad" title={n.seenAt ? `This node has not answered since ${when(n.seenAt, true)}` : 'This node has not answered yet'}>{n.live ? 'The details below are its last report, not its present state. ' : ''}{n.error}</Notice>}
      {n.maintenance && <Notice t="off" title="This node is in maintenance mode">It holds no virtual addresses. DNS still answers on its own address.</Notice>}
      <Tabs value={tab} onChange={setTab} tabs={[['state', 'State'], ['network', 'Network & VLANs'], ['history', 'Load over time'], ['config', 'Local settings'], ['adguard', 'AdGuard Home'], ['sync', 'Synchronization'], ['logs', 'Logs']]} />
      {tab === 'state' && <StateTab n={n} />}
      {tab === 'network' && <NodeNetworks node={n} />}
      {tab === 'history' && <Metrics id={id} />}
      {tab === 'config' && <LocalSettings n={n} reload={q.reload} />}
      {tab === 'adguard' && <AdGuard n={n} />}
      {tab === 'sync' && <NodeSync id={id} policy={n.policyId || "default"} />}
      {tab === 'logs' && <Logs n={n} />}
    </>}</Data>
  </Page>
}

function Actions({ n, reload }: { n: Any; reload: () => Promise<void> }) {
  return <>
    {can('operator') && <Button onClick={() => confirmThen(n.maintenance ? { title: `Return ${n.name} to service?`, body: 'It becomes eligible for virtual addresses again.', action: 'Return to service', run: async () => { await api('PATCH', '/nodes/' + n.id, { maintenance: false }); await reload() } }
      : { title: `Put ${n.name} into maintenance?`, body: 'Its virtual addresses move to other nodes. Clients that use the node by its own address keep working until you stop it.', action: 'Start maintenance', run: async () => { await api('PATCH', '/nodes/' + n.id, { maintenance: true }); await reload() } })}>{n.maintenance ? 'Return to service' : 'Maintenance'}</Button>}
    {can('admin') && !n.leader && <Button kind="danger" onClick={() => confirmThen({ title: `Remove ${n.name} from the cluster?`, danger: true, action: 'Remove node', body: <>Its certificate is revoked at once and it can only return with a new token. Its DNS service keeps running with the last configuration until you uninstall it.</>, run: async () => { const r = await api('DELETE', '/nodes/' + n.id); toast(r.informed ? 'Node removed' : 'Node removed. It could not be told, so it will show itself as disconnected', r.informed ? 'ok' : 'warn'); go('/nodes') } })}>Remove</Button>}
  </>
}

function StateTab({ n }: { n: Any }) {
  const l = n.live
  const act = useAction()
  const svc = (unit: string, action: string, name: string) => confirmThen({ title: `Restart ${name} on ${n.name}?`, body: unit === 'manager' ? 'DNS is not affected. The interface on this node is away for a few seconds.' : 'DNS on this node may pause for a few seconds. Other nodes keep answering.', action: 'Restart', run: async () => { await api('POST', `/nodes/${n.id}/service`, { unit, action }); toast(name + ' restarted') } })
  if (!l) return <Empty>This node has not reported yet.</Empty>
  const s = l.system, units: Record<string, [string, string]> = { 'adguard-cluster-manager': ['manager', 'Cluster manager'], 'adguard-cluster-manager-resolver': ['resolver', 'Recursive resolver'], unbound: ['resolver', 'Recursive resolver'], 'adguard-cluster-manager-vrrp': ['failover', 'Address failover'] }
  return <div class="grid xl:grid-cols-2 gap-x-7">
    <Section title="DNS">
      <Facts cols={1} items={[['AdGuard Home', l.agh.ok ? <State t="ok">Version {l.agh.version.replace('v', '')}</State> : <State t="bad">{l.agh.error}</State>], ['Answers DNS', l.agh.dnsOk ? <State t="ok">Yes, in {ms(l.agh.dnsUs)}</State> : <State t="bad">{l.agh.dnsError}</State>], ['Protection', l.agh.protection ? 'On' : l.agh.pausedMs ? `Paused for ${span(l.agh.pausedMs / 1000)}` : <State t="warn">Off</State>],
        ['Recursive resolver', !l.resolver.managed ? 'not managed here' : l.resolver.ok ? <State t="ok">Unbound {l.resolver.stats.version}</State> : <State t="bad">{l.resolver.error}</State>],
        ['Requests', l.totals ? num(l.totals.num_dns_queries) : 'no data'], ['Blocked', l.totals ? num(l.totals.num_blocked_filtering) + ' (' + pct(l.totals.num_blocked_filtering, l.totals.num_dns_queries) + ')' : 'no data'], ['Average answer time', l.totals ? l.totals.num_dns_queries ? ms(l.totals.avg_processing_time * 1e6) : 'no requests yet' : 'no data'],
        ['Query collection', !l.queries.enabled ? 'off' : l.queries.error ? <State t="warn">{l.queries.error}</State> : l.queries.at ? 'last read ' + ago(l.queries.at) : 'starting']]} />
    </Section>
    <Section title="Machine">
      <Facts cols={1} items={[['Operating system', l.distro], ['Architecture', `${l.arch}, ${s.cpus} CPU`], ['Running for', span(s.uptime)], ['CPU', <Meter value={s.cpu} max={100} label={`CPU ${s.cpu.toFixed(0)} percent`} />], ['Memory', <><Meter value={s.memUsed} max={s.memTotal} label="Memory used" /><span class="hint">{bytes(s.memUsed)} of {bytes(s.memTotal)}</span></>], ['Disk', <><Meter value={s.diskUsed} max={s.diskTotal} label="Disk used" /><span class="hint">{bytes(s.diskUsed)} of {bytes(s.diskTotal)}</span></>],
        ['Network since start', `${bytes(s.rxBytes)} in, ${bytes(s.txBytes)} out`], ['Clock', l.clockKnown ? l.clockSynced ? 'synchronized' : <State t="warn">Not synchronized</State> : 'cannot be checked here']]} />
    </Section>
    <Section title="Cluster membership">
      <Facts cols={1} items={[['Node ID', <span class="mono">{n.id}</span>], ['Role', n.leader ? 'Leader, voter' : n.role === 'voter' ? 'Voter' : 'Replica without a vote'], ['Cluster address', <span class="mono">{n.clusterAddr}</span>], ['Web interface', <a class="mono" href={'https://' + n.mgmtAddr}>{n.mgmtAddr}</a>], ['Configuration', <State t={syncWords[l.sync.status]?.[0] ?? 'off'}>{syncWords[l.sync.status]?.[1] ?? l.sync.status}, revision {l.sync.revision}</State>], ['Certificate valid until', when(l.certExpires)], ['Software', l.version], ['Joined', when(n.joinedAt)]]} />
      {l.sync.error && <p class="text-err mt-2 [overflow-wrap:anywhere]">{l.sync.error}</p>}
      {can('admin') && <div class="mt-3"><Button small busy={act.busy} disabled={!n.online} onClick={() => void act.run(() => api('POST', `/nodes/${n.id}/rotate-certificate`, {}), 'A new certificate is in use')}>Rotate certificate</Button>{act.error && <p class="text-err mt-1">{act.error}</p>}</div>}
    </Section>
    <Section title="Network" actions={<Link to={'/nodes/'+n.id+'?tab=network'}>Manage VLANs</Link>}>
      <table class="tbl -mx-3 -mt-2"><thead><tr><th>Interface</th><th>Address</th></tr></thead><tbody>{l.interfaces.map((i: Any) => <tr key={i.interface+'-'+i.prefix}><td>{i.interface}<div class="hint mono">{i.mac}</div>{(i.kind || i.parent || i.vlan) && <div class="hint">{[i.kind, i.vlan ? "VLAN "+i.vlan : "", i.parent ? "parent "+i.parent : "", i.managed ? "AGCM-managed" : ""].filter(Boolean).join(" · ")}</div>}</td><td class="mono">{i.prefix||'No address'} · {i.up?'Up':'Down'}</td></tr>)}</tbody></table>
      <p class="mt-3"><b class="font-semibold">Virtual addresses:</b> {l.vip.supported ? l.vip.owned.length ? `holds ${l.vip.owned.length}` : 'eligible, holds none' : l.vip.reason}</p>{l.vip.error && <p class="text-err">{l.vip.error}</p>}
    </Section>
    <Section title="Services" flush>
      <table class="tbl"><thead><tr><th>Service</th><th>State</th><th></th></tr></thead><tbody>{l.services.map((x: Any) => { const [u, name] = units[x.name] ?? ['adguard', 'AdGuard Home']; return <tr key={x.name}><td>{name}<div class="hint mono">{x.name}</div></td><td><State t={x.active ? 'ok' : x.present ? 'bad' : 'off'}>{x.state}</State></td><td class="num">{can('operator') && x.present && <Button small disabled={!n.online} onClick={() => svc(u, 'restart', name)}>Restart</Button>}</td></tr> })}</tbody></table>
    </Section>
  </div>
}

function Metrics({ id }: { id: string }) {
  const [h, setH] = useState('6')
  const q = useApi<Any[]>(`/nodes/${id}/metrics?hours=${h}`, [], 60000)
  return <>
    <div class="max-w-48 mb-4"><Select label="Period" value={h} onChange={setH} options={[['1', '1 hour'], ['6', '6 hours'], ['24', '1 day'], ['168', '7 days']]} /></div>
    <Data q={q}>{d => {
      const t = d.map(m => m.ts)
      const c = (title: string, series: Any[], f: (n: number) => string) => <div class="panel p-4"><Chart title={title} times={t} series={series} format={f} /></div>
      return <div class="grid xl:grid-cols-2 gap-5">
        {c('DNS requests per sample', [{ name: 'All', color: 'var(--chart)', points: d.map(m => m.queries) }, { name: 'Blocked', color: 'var(--chart2)', dash: true, points: d.map(m => m.blocked) }], num)}
        {c('DNS health check time', [{ name: 'Time', color: 'var(--chart)', points: d.map(m => m.dnsOk ? m.latencyMs : null) }], v => (v < 10 ? v.toFixed(1) : num(v)) + ' ms')}
        {c('CPU use', [{ name: 'CPU', color: 'var(--chart)', points: d.map(m => m.cpu) }], v => v.toFixed(0) + '%')}
        {c('Memory use', [{ name: 'Memory', color: 'var(--chart)', points: d.map(m => m.mem) }], v => v.toFixed(0) + '%')}
        {c('Network traffic per sample', [{ name: 'Received', color: 'var(--chart)', points: d.map(m => m.rx) }, { name: 'Sent', color: 'var(--chart2)', dash: true, points: d.map(m => m.tx) }], bytes)}
        {c('Disk use', [{ name: 'Disk', color: 'var(--chart)', points: d.map(m => m.disk) }], v => v.toFixed(0) + '%')}
      </div>
    }}</Data></>
}

function LocalSettings({ n, reload }: { n: Any; reload: () => Promise<void> }) {
  const cfg = useApi<Any>('/config?policy='+encodeURIComponent(n.policyId||'default'), ['config'])
  const policies=useApi<Any>('/policies',['config','cluster'])
  const [next,setNext]=useState(n.policyId||'default')
  const [name, setName] = useState(n.name)
  const act = useAction()
  const patch = (p: Any, m: string) => act.run(async () => { await api('PATCH', '/nodes/' + n.id, p); await reload() }, m)
  const a = can('admin')
  return <Data q={cfg}>{c => {
    const over = c.overrides[n.id] ?? {}
    return <>
      <Problem text={act.error} />
      <Section title="Name and role"><div class="grid sm:grid-cols-2 gap-4 items-end">
        <Input label="Node name" value={name} onChange={setName} disabled={!a} /><div><Button disabled={!a || name === n.name} busy={act.busy} onClick={() => void patch({ name }, 'Name saved')}>Save name</Button></div>
        <Select label="Voting role" disabled={!a} value={n.rolePinned ? n.role : ''} hint={n.rolePinned ? 'Set by hand. Automatic balancing leaves this node alone.' : `Automatic. Currently ${n.role === 'voter' ? 'a voter' : 'a replica without a vote'}.`} options={[['', 'Automatic'], ['voter', 'Always a voter'], ['nonvoter', 'Always a replica without a vote']]} onChange={v => void patch(v ? { role: v, rolePinned: true } : { rolePinned: false }, 'Role saved')} />
      </div></Section>
      <Section title="DNS policy" about="A node must use exactly one policy. Move it into maintenance and remove it from its existing VIPs before changing policy." actions={<Link to="/policies">Manage DNS policies</Link>}><div class="grid sm:grid-cols-2 gap-4 items-end"><Select label="Assigned policy" value={next} disabled={!a||!policies.data?.ready} options={(policies.data?.policies??[]).map((p:Any)=>[p.id,p.name])} onChange={setNext}/><Button disabled={!a||!n.maintenance||next===(n.policyId||'default')} busy={act.busy} onClick={()=>confirmThen({title:'Change this node’s DNS policy?',body:'The chosen policy will replace this node’s DNS settings and clear local overrides. Clients using its fixed address will also receive the new policy. Keep it in maintenance until synchronization finishes.',action:'Change policy',danger:true,run:async()=>{await api('POST','/nodes/'+n.id+'/policy',{policyId:next,confirm:true});await reload();await cfg.reload()}})}>Assign policy</Button></div></Section>
      {(n.policyId||'default')==='default'&&<><Section title="Settings this node keeps to itself" about="The cluster neither changes nor reviews a setting selected here. Edit it in this node's AdGuard Home."><div class="grid sm:grid-cols-2 lg:grid-cols-3 gap-2.5">
        {sectionOptions(c.titles).map(([k, l]) => <Check key={k} label={l} disabled={!a || act.busy} checked={(n.localSections??[]).includes(k)} onChange={v => void patch({ localSections: v ? [...(n.localSections??[]), k] : (n.localSections??[]).filter((x: string) => x !== k) }, 'Saved')} />)}</div></Section>
      <Section title="Overrides" about="The cluster still manages these settings, with a different value for this node." flush>{Object.keys(over).length ? <table class="tbl"><tbody>{Object.entries<Any>(over).map(([k, v]) => <tr key={k}><td><b class="font-semibold">{c.titles[k]}</b><div class="hint">By {v.by}, {when(v.updatedAt)}</div><details class="mt-1"><summary>Show value</summary><pre class="code mt-1 max-h-72">{JSON.stringify(v.value, null, 2)}</pre></details></td><td class="num">{can('operator') && <Button small onClick={() => confirmThen({ title: `Use the cluster value for ${c.titles[k]}?`, body: 'The override is deleted and the cluster value is applied to this node.', action: 'Remove override', run: async () => { await api('DELETE', `/config/overrides/${n.id}/${k}?policy=default`); await cfg.reload() } })}>Remove</Button>}</td></tr>)}</tbody></table> : <Empty>None. An override is created when you review a direct change and choose “Keep on this node only”.</Empty>}</Section></>}
    </>
  }}</Data>
}

function AdGuard({ n }: { n: Any }) {
  const act = useAction()
  const [cred, setCred] = useState<Any>(null)
  const [f, set] = useState({ user: '', password: '' })
  const [b, setB] = useState<Any[] | null>(null)
  const call = (name: string, body: Any = {}) => api('POST', `/nodes/${n.id}/${name}`, body).then(r => r.result)
  useEffect(() => { if (can('admin') && n.online) call('adguard-backups').then(setB).catch(() => setB([])) }, [n.id])
  const host = n.clusterAddr.replace(/:\d+$/, ''), port = (n.live?.agh.url || '').match(/:(\d+)$/)?.[1] ?? '80'
  if (!can('admin')) return <Empty>Only administrators can manage the AdGuard Home login and backups.</Empty>
  return <>
    <Problem text={act.error} />
    <Section title="Original interface" about="AdGuard Home's own interface keeps working. Changes made there are noticed and handled by your direct-change policy."><p class="mb-3"><a href={`http://${host}:${port}`} target="_blank" rel="noreferrer">Open AdGuard Home on {n.name}</a></p>
      {cred ? <Facts items={[['User', <span class="mono">{cred.user}</span>], ['Password', <span class="mono select-all">{cred.secretValue}</span>]]} /> : <Button small busy={act.busy} disabled={!n.online} onClick={() => void act.run(async () => setCred(await call('adguard-credentials')))}>Show login</Button>}
      <p class="hint mt-2">A login exists here only if setup installed AdGuard Home. Each node has its own random password.</p></Section>
    <Section title="Stored login" about="Update this after changing the password in AdGuard Home."><form class="grid sm:grid-cols-3 gap-4 items-end" onSubmit={e => { e.preventDefault(); void act.run(async () => { await call('adguard-login', f); set({ user: '', password: '' }) }, 'Login checked and saved') }}><Input label="User" value={f.user} onChange={user => set({ ...f, user })} required autocomplete="off" /><Input label="Password" type="password" value={f.password} onChange={password => set({ ...f, password })} required autocomplete="new-password" /><div><Button type="submit" busy={act.busy}>Check and save</Button></div></form></Section>
    <Section title="Copies of AdGuardHome.yaml" about="Exact copies stored on this node. One is made before adoption, updates and restores." flush actions={<Button small busy={act.busy} disabled={!n.online} onClick={() => void act.run(async () => { await call('adguard-backup'); setB(await call('adguard-backups')) }, 'Copy saved')}>Make a copy</Button>}>
      {b?.length ? <table class="tbl"><tbody>{b.map(x => <tr key={x.name}><td class="mono">{x.name}</td><td>{when(x.at)}</td><td class="num">{bytes(x.size)}</td><td class="num">{x.name.endsWith('.yaml') && <Button small onClick={() => confirmThen({ title: 'Restore this copy?', danger: true, action: 'Restore', body: `AdGuard Home on ${n.name} restarts with this file. If it does not start, the present file is put back. Afterwards the cluster reviews any setting that differs.`, run: async () => { await call('adguard-restore', { name: x.name }); toast('Restored') } })}>Restore</Button>}</td></tr>)}</tbody></table> : <Empty>{b ? 'No copies yet.' : 'Loading…'}</Empty>}</Section>
  </>
}

function NodeSync({ id, policy }: { id: string; policy: string }) {
  const q = useApi<Any>('/sync?policy=' + encodeURIComponent(policy), ['sync'])
  const nodes = useApi<Any[]>('/nodes')
  return <Data q={q}>{d => <SyncTable items={d.items.filter((t: Any) => t.node === id)} names={Object.fromEntries((nodes.data ?? []).map(n => [n.id, n.name]))} />}</Data>
}

function Logs({ n }: { n: Any }) {
  const [unit, setUnit] = useState('manager')
  const q = useApi<Any>(can('operator') ? `/nodes/${n.id}/logs/${unit}?lines=400` : null)
  if (!can('operator')) return <Empty>Operators and administrators can read logs.</Empty>
  return <><div class="flex flex-wrap items-end gap-3 mb-3"><div class="w-60"><Select label="Component" value={unit} onChange={setUnit} options={[['manager', 'Cluster manager'], ['adguard', 'AdGuard Home'], ['resolver', 'Recursive resolver'], ['failover', 'Address failover']]} /></div><Button onClick={() => void q.reload()}>Refresh</Button></div>
    <Data q={q}>{d => <pre class="code max-h-[34rem]" tabIndex={0}>{d.text || 'The log is empty.'}</pre>}</Data></>
}

