import { useState } from 'preact/hooks'
import { Any, api, can, policyID, ms, plural, useApi, useLocation, go, when } from '../lib'
import { Button, Data, Dialog, Diff, Empty, Facts, Json, Link, Missing, Page, Problem, Section, State, Tabs, toast, Tone, useAction } from '../ui'
import { syncWords } from './shared'

const kinds: Record<string, string> = { apply: 'Apply change', restore: 'Restore cluster value', import: 'Import from node' }
const stat: Record<string, [Tone, string]> = { applied: ['ok', 'Applied and verified'], applying: ['wait', 'Applying'], partial: ['warn', 'Partly applied'], failed: ['bad', 'Failed'] }
const results: Record<string, [Tone, string]> = { applied: ['ok', 'Applied and verified'], imported: ['ok', 'Imported'], partial: ['warn', 'Partly applied'], 'rolled back': ['bad', 'Failed, previous value restored'], failed: ['bad', 'Failed'] }

export function Sync() {
  const { query } = useLocation()
  const tab = query.get('tab') ?? 'log'
  const cfg = useApi<Any>('/config', ['config', 'sync'])
  const nodes = useApi<Any[]>('/nodes', ['cluster', 'status', 'sync'], 15000)
  const q = useApi<Any>('/sync', ['sync'], 30000)
  const act = useAction()
  const open = Object.values<Any>(cfg.data?.pending ?? {}).filter(p => p.status === 'open').sort((a, b) => a.detectedAt < b.detectedAt ? 1 : -1)
  const names = Object.fromEntries((nodes.data ?? []).map(n => [n.id, n.name]))
  return <Page title="Synchronization" about="Every change that was sent to a node, what the node answered, and whether it was verified." actions={can('operator') && <Button busy={act.busy} onClick={() => void act.run(async () => { await api('POST', '/sync/run', {}); await q.reload() }, 'All nodes are checking now')}>Check now</Button>}>
    <Tabs value={tab} onChange={t => go('/sync?tab=' + t, true)} tabs={[['log', 'Transactions'], ['review', `Review${open.length ? ` (${open.length})` : ''}`], ['nodes', 'Per node'], ['coverage', 'What is synchronized']]} />
    <Problem text={act.error} />
    {tab === 'log' && <Data q={q} skeleton="table">{d => <><Missing items={d.missing} /><SyncTable items={d.items} names={names} /></>}</Data>}
    {tab === 'review' && <Data q={cfg}>{c => open.length ? <>{open.map(p => <Review key={p.id} p={p} title={c.titles[p.section]} node={names[p.node] ?? p.node} reload={cfg.reload} />)}</> : <div class="panel"><Empty>Nothing is waiting. When someone changes a setting directly in AdGuard Home, it appears here. The policy for this is under <Link to="/settings">Settings</Link>.</Empty></div>}</Data>}
    {tab === 'nodes' && <Data q={nodes}>{all => {const l=all.filter(n=>(n.policyId||'default')===policyID());return <div class="panel overflow-x-auto"><table class="tbl"><thead><tr><th>Setting</th>{l.map(n => <th key={n.id}>{n.name}</th>)}</tr></thead><tbody>
      <tr><td class="font-semibold">Overall</td>{l.map(n => <td key={n.id}>{n.online && n.live ? <State t={syncWords[n.live.sync.status]?.[0] ?? 'off'}>{syncWords[n.live.sync.status]?.[1] ?? n.live.sync.status}<div class="hint">Revision {n.live.sync.revision} of {n.live.sync.target}</div></State> : <State t="bad">Offline. Catches up when it returns</State>}</td>)}</tr>
      {Object.entries<string>(cfg.data?.titles ?? {}).map(([k, t]) => <tr key={k}><td>{t}</td>{l.map(n => { const s = n.online ? n.live?.sync.sections?.[k] : undefined; return <td key={n.id} class="[overflow-wrap:anywhere]">{!s ? <span class="text-dim">{n.online ? 'not used' : 'unknown'}</span> : s === 'in sync' || s === 'imported' ? <State t="ok">In sync</State> : s === 'node override' ? <State t="off">Own value</State> : s === 'managed locally' ? <State t="off">Managed locally</State> : <State t="warn">{s}</State>}</td> })}</tr>)}</tbody></table></div>}}</Data>}
    {tab === 'coverage' && <Coverage />}
  </Page>
}

export function SyncTable({ items, names }: { items: Any[]; names: Record<string, string> }) {
  const [pick, setPick] = useState<Any>(null)
  return <><div class="panel overflow-x-auto">{items.length ? <table class="tbl"><thead><tr><th>Time</th><th>Node</th><th>Change</th><th>Revision</th><th>Result</th><th class="num">Duration</th></tr></thead><tbody>{items.map(t => <tr key={t.id} data-link onClick={() => setPick(t)}>
    <td class="whitespace-nowrap">{when(t.started, true)}</td><td>{names[t.node] ?? t.node}</td><td class="min-w-60"><button class="text-left underline underline-offset-2" onClick={e => { e.stopPropagation(); setPick(t) }}>{t.message || kinds[t.kind]}</button><div class="hint">{kinds[t.kind] ?? t.kind}{t.origin ? ', from ' + (names[t.origin] ?? 'a former node') : ''}{t.attempt > 1 ? `, attempt ${t.attempt}` : ''}</div></td>
    <td>{t.revision || ''}</td><td><State t={stat[t.status]?.[0] ?? 'off'}>{stat[t.status]?.[1] ?? t.status}</State></td><td class="num">{t.ended ? ms((t.ended - t.started) * 1000) : 'running'}</td></tr>)}</tbody></table> : <Empty>No transactions yet. They appear as soon as a node has something to apply.</Empty>}</div>
    {pick && <Transaction t={pick} names={names} onClose={() => setPick(null)} />}</>
}

const stageWords: Record<string, string> = { proposed: 'Proposed', validated: 'Validated', committed: 'Saved by a majority', received: 'Received by the node', applying: 'Applying', verified: 'Read back and compared', acknowledged: 'Recorded by the cluster', detected: 'Detected' }

function Transaction({ t, names, onClose }: { t: Any; names: Record<string, string>; onClose: () => void }) {
  const q = useApi<Any>(`/sync/${t.node}/${t.id}`, ['sync'])
  return <Dialog title={t.message || kinds[t.kind]} wide onClose={onClose}><Data q={q}>{d => <>
    {d.error && <p class="text-err [overflow-wrap:anywhere]">{d.error}</p>}
    <Facts items={[['Transaction', <span class="mono">{d.id}</span>], ['Operation', kinds[d.kind] ?? d.kind], ['Revision', d.revision || 'not yet assigned'], ['Author', d.actor || 'system'], ['Origin', names[d.origin] ?? 'unknown'], ['Destination', names[d.node] ?? d.node], ['Attempt', d.attempt], ['Result', <State t={stat[d.status]?.[0] ?? 'off'}>{stat[d.status]?.[1] ?? d.status}</State>]]} />
    <div><h3 class="mb-2">Steps</h3><ol class="flex flex-wrap gap-x-6 gap-y-2">{d.stages?.map((s: Any, i: number) => <li key={i} class="flex gap-2"><span class="text-dim">{i + 1}.</span><span>{stageWords[s.name] ?? s.name}<div class="hint">{new Date(s.at).toLocaleTimeString()}.{String(s.at % 1000).padStart(3, '0')}</div></span></li>)}</ol></div>
    <div><h3 class="mb-2">Differences</h3><div class="grid gap-3">{d.diffs?.map((x: Any) => <details key={x.section} open={d.diffs.length === 1}><summary class="py-1"><b class="font-semibold">{x.section}</b> <State t={results[x.result]?.[0] ?? 'off'}>{results[x.result]?.[1] ?? x.result}</State></summary>{x.error && <p class="text-err mb-2 [overflow-wrap:anywhere]">{x.error}</p>}<Diff before={x.before} after={x.after} left="On the node before" right="Requested by the cluster" />{x.verified && x.verified !== x.after && <div class="mt-2"><h3 class="mb-1">Value read back</h3><Json text={x.verified} /></div>}</details>)}</div></div>
    <div><h3 class="mb-2">Requests to AdGuard Home and the resolver</h3>{d.ops?.length ? <div class="grid gap-1.5">{d.ops.map((o: Any) => <details key={o.seq} class="border border-line rounded"><summary class="px-3 py-1.5"><span class="mono">{o.method} {o.path}</span> <span class={o.error ? 'text-err' : 'text-dim'}>{o.status || 'no answer'}, {ms(o.us)}</span></summary><div class="grid md:grid-cols-2 gap-3 p-3 pt-1"><div><p class="font-medium mb-1">Sent</p>{o.request ? <Json text={o.request} /> : <p class="hint">No body</p>}</div><div><p class="font-medium mb-1">Received</p>{o.error && <p class="text-err [overflow-wrap:anywhere]">{o.error}</p>}{o.response ? <Json text={o.response} /> : <p class="hint">Empty answer</p>}</div></div></details>)}</div> : <p class="hint">No request was needed.</p>}<p class="hint mt-2">Passwords, tokens and keys are removed before anything is stored.</p></div>
  </>}</Data></Dialog>
}

function Review({ p, title, node, reload }: { p: Any; title: string; node: string; reload: () => Promise<void> }) {
  const act = useAction()
  const go = (action: string, m: string) => void act.run(async () => { await api('POST', '/config/pending/' + p.id, { action }); toast(m); await reload() })
  return <Section title={`${title} on ${node}`} about={<>{p.kind === 'conflict' ? 'Both the node and the cluster changed this setting. Nothing was overwritten.' : 'Changed directly in AdGuard Home.'} Noticed {when(p.detectedAt)}. Cluster value from revision {p.clusterRevision}.</>}>
    <Diff before={p.clusterValue} after={p.localValue} left="Cluster value" right={`Value on ${node}`} /><Problem text={act.error} />
    {can('operator') && <div class="flex flex-wrap gap-2 mt-3"><Button kind="primary" busy={act.busy} onClick={() => go('accept', 'Accepted for all nodes in this policy')}>Use on all nodes in this policy</Button>{policyID()==='default'&&<Button busy={act.busy} onClick={() => go('override', 'Kept on ' + node)}>Keep on this node only</Button>}<Button busy={act.busy} onClick={() => go('reject', 'The cluster value is being restored')}>Restore cluster value</Button></div>}
  </Section>
}

function Coverage() {
  const q = useApi<Any>('/config/capabilities')
  const scope: Record<string, string> = { cluster: 'All nodes', node: 'Each node separately', unsupported: 'Not available through the API' }
  return <Data q={q}>{d => <><p class="mb-4 max-w-[46rem]">Checked against the official AdGuard Home 1.0.3 API. Version {d.minimum} or newer is required. {plural(d.matrix.filter((m: Any) => m.scope === 'cluster').length, 'group')} of settings are synchronized.</p><div class="panel overflow-x-auto"><table class="tbl"><thead><tr><th>AdGuard Home setting</th><th>Applies to</th><th>Read with</th><th>Written with</th><th>Restart</th></tr></thead><tbody>{d.matrix.map((m: Any) => <tr key={m.setting}><td class="min-w-56">{m.setting}{m.notes && <div class="hint">{m.notes}</div>}</td><td>{scope[m.scope]}</td><td class="mono">{m.read}</td><td class="mono">{m.write}</td><td>{m.restart ? 'yes' : 'no'}</td></tr>)}</tbody></table></div></>}</Data>
}
