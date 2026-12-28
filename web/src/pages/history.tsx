import { useState } from 'preact/hooks'
import { Any, api, can, go, useApi, useLocation, when } from '../lib'
import { Button, confirmThen, Data, Dialog, Diff, Empty, Missing, Page, Tabs, toast } from '../ui'
import { EventTable } from './overview'

const src: Record<string, string> = { ui: 'this interface', api: 'an API token', import: 'a direct change in AdGuard Home', rollback: 'a rollback', setup: 'setup', restore: 'a backup' }
const ops: Record<string, string> = { 'config.propose': 'Changed configuration', 'node.patch': 'Changed a node', 'node.enroll': 'Node joined', 'node.remove': 'Removed a node', 'enrolltoken.put': 'Created an enrollment token', 'enrolltoken.delete': 'Revoked an enrollment token', 'user.put': 'Changed a user', 'user.delete': 'Deleted a user', 'apitoken.put': 'Created an API token', 'apitoken.delete': 'Revoked an API token', 'session.revoke': 'Ended a session', 'vip.put': 'Changed a virtual address', 'vip.delete': 'Deleted a virtual address', 'settings.put': 'Changed settings', 'cluster.bootstrap': 'Created the cluster', 'cluster.rename': 'Renamed the cluster', 'cluster.recover': 'Recovered the cluster', 'override.put': 'Set a node override', 'override.delete': 'Removed a node override', 'pending.put': 'Recorded a direct change', 'pending.resolve': 'Resolved a direct change', 'pending.clear': 'Direct change no longer present', 'backup.create': 'Created a backup', 'backup.download': 'Downloaded a backup', 'update.start': 'Started an update', 'update.cancel': 'Stopped an update', 'node.service': 'Controlled a service', 'node.sync': 'Started synchronization', 'node.flush': 'Cleared a cache', 'node.rotate-certificate': 'Rotated a certificate', 'node.adguard-credentials': 'Viewed an AdGuard Home login', 'node.adguard-login': 'Updated an AdGuard Home login', 'node.adguard-backup': 'Copied AdGuardHome.yaml', 'node.adguard-restore': 'Restored AdGuardHome.yaml', 'node.adguard-backups': 'Listed AdGuard Home copies' }

export function History() {
  const tab = useLocation().query.get('tab') ?? 'config'
  const nodes = useApi<Any[]>('/nodes'), names = Object.fromEntries((nodes.data ?? []).map(n => [n.id, n.name]))
  return <Page title="History"><Tabs value={tab} onChange={t => go('/history?tab=' + t, true)} tabs={[['config', 'Configuration'], ['events', 'Events'], ...(can('operator') ? [['audit', 'Who did what'] as [string, string]] : [])]} />
    {tab === 'config' && <Revisions names={names} />}{tab === 'events' && <Events names={names} />}{tab === 'audit' && <Audit names={names} />}</Page>
}

function Revisions({ names }: Any) {
  const q = useApi<Any[]>('/config/history', ['config']), cfg = useApi<Any>('/config', ['config'])
  const [pick, setPick] = useState<number | null>(null)
  const rev = useApi<Any>(pick ? '/config/history/' + pick : null)
  return <Data q={q} empty="No changes yet.">{l => <><div class="panel overflow-x-auto"><table class="tbl"><thead><tr><th class="num">Revision</th><th>Time</th><th>Change</th><th>By</th><th></th></tr></thead><tbody>{l.map((r, i) => <tr key={r.revision}><td class="num">{r.revision}</td><td class="whitespace-nowrap">{when(r.at)}</td><td class="min-w-60"><button class="text-left underline underline-offset-2" onClick={() => setPick(r.revision)}>{r.message}</button><div class="hint">{r.changed.map((k: string) => cfg.data?.titles[k] ?? k).join(', ')}</div></td><td>{r.by}<div class="hint">through {src[r.source] ?? r.source}{names[r.origin] ? ' on ' + names[r.origin] : ''}</div></td>
    <td class="num">{i === 0 ? <span class="hint">Current</span> : can('admin') && <Button small onClick={() => confirmThen({ title: `Go back to revision ${r.revision}?`, body: `Everything changed since ${when(r.at)} is undone on every node in this policy. This creates a new revision, so you can return to the present state later.`, action: 'Roll back', run: async () => { await api('POST', '/config/rollback', { revision: r.revision }); toast('Rolled back. The nodes are applying it'); await q.reload() } })}>Roll back to this</Button>}</td></tr>)}</tbody></table></div>
    {pick && <Dialog title={'Revision ' + pick} wide onClose={() => setPick(null)}><Data q={rev}>{d => <><p>{d.message}, by {d.by}, {when(d.at, true)}</p>{d.changed.map((k: string) => <div key={k}><h3 class="mb-1.5">{cfg.data?.titles[k] ?? k}</h3><Diff before={d.before?.[k]} after={d.after?.[k]} /></div>)}</>}</Data></Dialog>}</>}</Data>
}

function Events({ names }: Any) {
  const [c, setC] = useState('')
  const q = useApi<Any>('/events?class=' + c, ['event'])
  return <><div class="flex flex-wrap gap-2 mb-4" role="group" aria-label="Kind of event">{[['', 'All'], ['cluster', 'Cluster'], ['dns', 'DNS'], ['vip', 'Virtual IPs'], ['sync', 'Synchronization'], ['security', 'Security'], ['update', 'Updates'], ['backup', 'Backups'], ['system', 'System']].map(([k, l]) => <Button small key={k} aria-pressed={c === k} kind={c === k ? 'primary' : undefined} onClick={() => setC(k)}>{l}</Button>)}</div><Data q={q} skeleton="log">{d => <><Missing items={d.missing} /><div class="panel overflow-x-auto"><EventTable items={d.items} names={names} empty="No events of this kind." /></div></>}</Data></>
}

function Audit({ names }: Any) {
  const q = useApi<Any[]>('/audit', ['config', 'settings', 'cluster'])
  return <Data q={q}>{l => l.length ? <div class="panel overflow-x-auto"><table class="tbl"><thead><tr><th>Time</th><th>Who</th><th>Action</th><th>Details</th></tr></thead><tbody>{[...l].sort((a, b) => b.ts - a.ts).map(a => <tr key={a.index}><td class="whitespace-nowrap">{when(a.ts, true)}</td><td>{a.actor}<div class="hint">{[a.ip, names[a.node]].filter(Boolean).join(' on ')}</div></td><td class="whitespace-nowrap">{ops[a.op] ?? a.op}{a.error && <div class="text-err whitespace-normal">Refused: {a.error}</div>}</td><td class="mono text-dim">{a.detail.length > 240 ? <details><summary>Show</summary>{a.detail}</details> : a.detail}</td></tr>)}</tbody></table></div> : <div class="panel"><Empty>Nothing recorded yet.</Empty></div>}</Data>
}
