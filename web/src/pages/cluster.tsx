import { useState } from 'preact/hooks'
import { ago, Any, api, can, ms, plural, useApi, go, useLocation, when } from '../lib'
import { Button, Check, confirmThen, Data, Dialog, Empty, Facts, Input, Link, Notice, Page, Section, State, Tabs, toast, useAction } from '../ui'
import { AddNode } from './nodes'
import { FlowMap, nodeHealth } from './shared'

export function Cluster() {
  const q = useApi<Any>('/cluster', ['cluster', 'status', 'vip', 'sync', 'settings'], 15000)
  const [add, setAdd] = useState(false)
  const [rename, setRename] = useState<string | null>(null)
  const [pick, setPick] = useState<string | null>(null)
  const act = useAction()
  const tabs: [string,string][] = [['overview','Overview'],['connections','Connections'],['voting','Voting'],['discovery','Discovery'],['identity','Identity']]
  const requested = useLocation().query.get('tab')
  const tab = tabs.some(([k])=>k===requested) ? requested! : 'overview'
  return <Page title="Cluster" about="One node leads configuration changes. Every healthy node answers DNS, whoever leads." actions={can('admin') && <>
    <Button onClick={() => setRename(q.data?.cluster.name ?? '')}>Rename</Button><Button kind="primary" onClick={() => setAdd(true)}>Add node</Button></>}>
    <Tabs tabs={tabs} value={tab} onChange={t=>go('/cluster?tab='+t,true)}/>
    <Data q={q} skeleton="cluster">{d => {
      const c = d.cluster, n2 = d.nodes.length === 2
      const sel = d.nodes.find((n: Any) => n.id === pick) ?? d.nodes.find((n: Any) => n.leader) ?? d.nodes[0]
      return <>
        {n2 && <Notice t="warn" title="Two nodes keep DNS available, but not configuration changes">If the voting node fails, the other one keeps answering DNS and changes wait. Add a third node for automatic takeover.</Notice>}
        {tab==='overview' && <FlowMap cluster={c} nodes={d.nodes} vips={d.vips} />}
        {tab==='connections' && <Section title="Connections" about="Choose a node to see how it connects to the others.">
          <div class="overflow-x-auto"><Topology nodes={d.nodes} vips={d.vips} pick={sel?.id} onPick={setPick} /></div>
          {sel && <div class="mt-4 pt-4 border-t border-line"><div class="flex flex-wrap justify-between gap-2 mb-2"><h3><Link to={'/nodes/' + sel.id}>{sel.name}</Link></h3>
            {can('admin') && !sel.leader && sel.role === 'voter' && <Button small disabled={!sel.online} onClick={() => confirmThen({ title: `Make ${sel.name} the leader?`, body: 'Changes pause for a moment while leadership moves. DNS is not affected.', action: 'Transfer leadership', run: async () => { await api('POST', '/cluster/transfer', { node: sel.id }); toast(sel.name + ' now leads'); await q.reload() } })}>Make leader</Button>}</div>
            <Facts cols={3} items={[['Role', sel.leader ? 'Leader, voter' : sel.role === 'voter' ? 'Voter' : 'Replica without a vote'], ['State', <State t={nodeHealth(sel)[0]}>{nodeHealth(sel)[1]}</State>], ['Address', <span class="mono">{sel.clusterAddr}</span>],
              ['Configuration revision', sel.applied ? sel.applied.revision : 'none yet'], ['Replication lag', sel.lag < 0 ? 'unknown' : sel.lag === 0 ? 'none' : plural(sel.lag, 'entry', 'entries')], ['Round trip', sel.self ? 'this node' : sel.online ? ms(sel.rttUs) : 'no answer'],
              ['Last report', sel.seenAt ? ago(sel.seenAt) : 'never'], ['Clock difference', sel.self ? 'this node' : sel.online ? Math.abs(sel.skewMs) < 1000 ? 'under a second' : <State t="warn">{(sel.skewMs / 1000).toFixed(1)} s</State> : 'unknown'], ['Joined', when(sel.joinedAt)]]} /></div>}
        </Section>}
        {tab==='voting' && <Section title="Voting">
          <div class="grid gap-4">
            <p class="max-w-[46rem]">{c.voters === 1 ? 'This cluster has one voter, so it cannot replace a failed leader.' : `A change is saved when ${c.quorum} of ${c.voters} voters store it. This cluster accepts changes with up to ${plural(c.tolerates, 'failed voter')}.`} Without a majority, DNS, filtering and recursion continue on every node with the last saved configuration.</p>
            <Check label="Choose voters automatically" hint="Keeps an odd number of voters: one for two nodes, three for three or four, five for five or more. Two voters would be worse than one, because either failure would stop changes. Roles set by hand on a node page are left alone." checked={d.autoVoters} disabled={!can('admin')} onChange={v => void act.run(async () => { const s = await api('GET', '/settings'); await api('PUT', '/settings', { settings: { ...s.settings, autoVoters: v }, secrets: {} }); await q.reload() }, 'Saved')} />
            {act.error && <p class="text-err">{act.error}</p>}
          </div>
        </Section>}
        {tab==='discovery' && <Section title="Found on this network" about="Machines that run this software and do not belong to the cluster. Being listed here gives them no access." flush>
          {d.discovered.length ? <table class="tbl"><thead><tr><th>Name</th><th>Address</th><th>State</th><th>Version</th></tr></thead><tbody>{d.discovered.map((x: Any) => <tr key={x.node}><td>{x.name}<div class="hint">{x.platform}</div></td><td class="mono"><a href={'https://' + x.mgmt} target="_blank" rel="noreferrer">{x.mgmt}</a></td><td>{x.open ? <State t="wait">Waiting for setup</State> : `Member of “${x.clusterName}”`}</td><td>{x.version}</td></tr>)}</tbody></table>
            : <Empty>None right now. Install the software on another machine and it appears here. Machines on other networks join with a token and an address.</Empty>}
        </Section>}
        {tab==='identity' && <Section title="Identity"><Facts items={[['Cluster ID', <span class="mono">{c.id}</span>], ['Created', when(c.createdAt)], ['Consensus term', c.raft.term], ['Last log entry', c.raft.lastIndex], ['Last snapshot at entry', c.raft.lastSnapshotIndex], ['Recoveries', c.generation - 1]]} /></Section>}
      </>
    }}</Data>
    {add && <AddNode onClose={() => setAdd(false)} />}
    {rename !== null && <Dialog title="Rename cluster" onClose={() => setRename(null)} footer={<Button kind="primary" busy={act.busy} onClick={async () => { if (await act.run(() => api('POST', '/cluster/rename', { name: rename }), 'Renamed')) { setRename(null); void q.reload() } }}>Rename</Button>}><Input label="Cluster name" value={rename} onChange={setRename} autofocus />{act.error && <p class="text-err">{act.error}</p>}</Dialog>}
  </Page>
}

function Topology({ nodes, vips, pick, onPick }: { nodes: Any[]; vips: Any[]; pick: string; onPick: (id: string) => void }) {
  const W = 760, H = nodes.length > 5 ? 420 : 320, cx = W / 2, cy = H / 2
  const pos = nodes.map((_, i) => { const a = -Math.PI / 2 + i * 2 * Math.PI / nodes.length; return nodes.length === 1 ? [cx, cy] : [cx + Math.cos(a) * (W / 2 - 120), cy + Math.sin(a) * (H / 2 - 52)] })
  const p = nodes.findIndex(n => n.id === pick)
  return <svg viewBox={`0 0 ${W} ${H}`} class="w-full min-w-[34rem] max-w-[56rem] mx-auto block" role="group" aria-label="Cluster connections">
    {nodes.map((a, i) => nodes.slice(i + 1).map((b, k) => {
      const j = i + 1 + k, up = a.online && b.online, hot = i === p || j === p
      return <line key={a.id + b.id} x1={pos[i][0]} y1={pos[i][1]} x2={pos[j][0]} y2={pos[j][1]} stroke={up ? hot ? 'var(--accent)' : 'var(--line)' : 'var(--err)'} stroke-width={hot ? 2 : 1.2} stroke-dasharray={up ? undefined : '5 5'} />
    }))}
    {nodes.map((n, i) => {
      const [t, w] = nodeHealth(n), v = vips.filter(x => x.owners.includes(n.id)), [x, y] = pos[i]
      return <g key={n.id} role="button" tabIndex={0} aria-pressed={n.id === pick} style="cursor:pointer" onClick={() => onPick(n.id)} onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onPick(n.id) } }}>
        <rect x={x - 82} y={y - 27} width="164" height="54" rx="10" fill="var(--surface)" stroke={n.id === pick ? 'var(--accent)' : t === 'bad' ? 'var(--err)' : 'var(--line2)'} stroke-width={n.id === pick ? 2.5 : 1.2} />
        <text x={x} y={y - 4} text-anchor="middle" font-size="16" font-weight="600" fill="var(--ink)">{n.name.length > 17 ? n.name.slice(0, 16) + '…' : n.name}{' '}</text>
        <text x={x} y={y + 15} text-anchor="middle" font-size="13" fill={t === 'bad' ? 'var(--err)' : 'var(--dim)'}>{n.leader ? 'Leader' : n.role === 'voter' ? 'Voter' : 'Replica'}, {w.toLowerCase()}</text>
        {v.map((q, k) => <g key={q.vip.id}><rect x={x - 62} y={y + 29 + k * 21} width="124" height="19" fill="var(--coppertint)" /><rect x={x - 62} y={y + 29 + k * 21} width="4" height="19" fill="var(--copper)" /><text x={x + 2} y={y + 43 + k * 21} text-anchor="middle" font-size="13" font-weight="600" fill="var(--coppertext)">{q.vip.address.split('/')[0]}</text></g>)}
      </g>
    })}
  </svg>
}

