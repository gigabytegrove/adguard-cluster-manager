import { useState } from 'preact/hooks'
import { Any, api, can, useApi, when } from '../lib'
import { Button, Check, confirmThen, Data, Empty, Link, Missing, Notice, Page, Problem, Section, State, Tone, toast, useAction } from '../ui'

const stepTone: Record<string, [Tone, string]> = { waiting: ['wait', 'Waiting'], running: ['wait', 'Running'], done: ['ok', 'Installed and verified'], failed: ['bad', 'Failed'], skipped: ['off', 'Skipped'] }
const comp: Record<string, string> = { manager: 'Cluster manager', adguard: 'AdGuard Home', unbound: 'Unbound', keepalived: 'Keepalived', os: 'OS package updates', reboot: 'Restart operating system' }

export function Updates() {
  const q = useApi<Any>('/updates', ['update'], 60000)
  const [sel, setSel] = useState<string[] | null>(null)
  const [major, setMajor] = useState(false)
  const act = useAction()
  const names = Object.fromEntries((q.data?.nodes ?? []).map((n: Any) => [n.node, n.name]))
  return <Page title="Updates" about="Updates run on one node at a time. Each node must answer DNS and be in sync again before the next one starts." actions={<Button busy={act.busy} onClick={() => void act.run(async () => { await api('GET', '/updates?refresh=1'); await q.reload() }, 'Checked the official sources')}>Check for updates</Button>}>
    <Problem text={act.error} />
    <Data q={q}>{d => {
      const p = d.plan, run = p?.status === 'running', avail = new Map<string, Any>()
      for (const n of d.nodes) for (const c of n.data ?? []) if ((c.update || c.key === 'os' || c.key === 'reboot') && c.supported) avail.set(c.key, { ...c, major: c.major || avail.get(c.key)?.major })
      const keys = sel ?? [...avail.values()].filter(c => !c.major && c.key !== 'os' && c.key !== 'reboot').map(c => c.key), hasMajor = [...avail.values()].some(c => keys.includes(c.key) && c.major)
      return <>
        {p && <Section title={run ? 'Update in progress' : 'Last update'} about={`Started ${when(p.createdAt)} by ${p.createdBy}`} actions={run && can('admin') && !p.steps.some((s: Any) => s.status === 'running' && (s.component === 'os' || s.component === 'reboot')) && <Button small onClick={() => confirmThen({ title: 'Stop after the current node?', body: 'The step that is running finishes. Remaining nodes keep their present versions.', action: 'Stop update', run: async () => { await api('POST', '/updates/cancel', {}); await q.reload() } })}>Stop</Button>}>
          {p.status === 'failed' && <Notice t="bad" title="The update stopped">{p.error}</Notice>}{p.status === 'cancelled' && <Notice t="off" title="The update was stopped by an administrator" />}{p.status === 'done' && <Notice t="ok" title="Every step was verified" />}
          <ol class="grid gap-2">{p.steps.map((s: Any, i: number) => <li key={i} class="flex flex-wrap gap-x-4 gap-y-1 border-b border-line pb-2"><span class="w-6 text-dim">{i + 1}.</span><span class="font-semibold">{names[s.node] ?? s.node}</span><span>{comp[s.component]} {s.component !== 'os' && s.component !== 'reboot' && `${s.from} to ${s.to}`}</span><State t={stepTone[s.status]?.[0] ?? 'off'}>{stepTone[s.status]?.[1] ?? s.status}</State>{s.log?.length > 0 && <details class="w-full pl-10" open={s.status === 'running' || s.status === 'failed'}><summary class="hint">Details</summary>{s.log.map((l: string, k: number) => <div key={k} class="mono text-dim">{l}</div>)}</details>}</li>)}</ol></Section>}
        <Missing items={d.nodes.filter((n: Any) => !n.ok)} />
        {!run && <Section title="Install updates">{!avail.size ? <p>Every component that was checked is up to date.</p> : <div class="grid gap-3">
          {[...avail.values()].map(c => <Check key={c.key} label={c.key === 'os' || c.key === 'reboot' ? comp[c.key] : `${comp[c.key]} ${c.available}`} checked={keys.includes(c.key)} hint={<>{c.major && <State t="warn">A new major version. Read its release notes first. </State>}{(c.key === 'os' || c.key === 'reboot') && c.notes}{c.url && <a href={c.url} target="_blank" rel="noreferrer">Release notes</a>}</>} onChange={v => setSel(v ? [...keys, c.key] : keys.filter(k => k !== c.key))} />)}
          {hasMajor && <Check label="Allow the major version change" checked={major} onChange={setMajor} />}
          <p class="hint max-w-[46rem]">For each node: back up, enter maintenance, move virtual addresses and leadership away, install, test DNS, compare the configuration, return to service. If a node fails, the update stops. OS package changes cannot be automatically rolled back. OS updates and restarts require at least two healthy DNS nodes.</p>
          {can('admin') && <div><Button kind="primary" disabled={!keys.length || hasMajor && !major} busy={act.busy} onClick={() => confirmThen({ title: 'Start the rolling update?', body: `${keys.map(k => comp[k]).join(', ')} on every node that needs it, one node at a time.`, action: 'Start update', run: async () => { await api('POST', '/updates/plan', { components: keys, allowMajor: major }); toast('The update has started'); await q.reload() } })}>Update nodes one by one</Button></div>}</div>}</Section>}
        <Section title="Installed versions" flush><table class="tbl"><thead><tr><th>Node</th><th>Component</th><th>Installed</th><th>Available</th><th>Source</th></tr></thead><tbody>{d.nodes.flatMap((n: Any) => (n.data ?? []).map((c: Any, i: number) => <tr key={n.node + c.key}><td class="font-semibold">{i ? '' : n.name}</td><td>{comp[c.key]}</td><td>{c.installed || 'unknown'}</td><td>{c.key === 'os' || c.key === 'reboot' ? <State t={c.supported ? 'ok' : 'off'}>{c.supported ? 'Available on demand' : 'Unsupported'}</State> : c.update ? <State t="warn">{c.available}</State> : c.available ? <State t="ok">Up to date</State> : <State t="off">Unknown</State>}{c.notes && <div class="hint">{c.notes}</div>}</td><td>{c.source}</td></tr>))}</tbody></table>{!d.nodes.length && <Empty>No node has answered.</Empty>}</Section>
        <p class="hint">AdGuard Home and Windows packages are verified against the checksums their authors publish. Linux packages are verified by the package manager. <Link to="/settings">Automatic checks and schedule</Link></p>
      </>
    }}</Data>
  </Page>
}
