import { useEffect, useRef, useState } from 'preact/hooks'
import { Any, api, can, go, plural, useApi, useLinked, useLocation, when } from '../lib'
import { Button, Check, confirmThen, Data, Empty, Glyph, Link, Missing, Notice, Page, Problem, Section, State, Tabs, Tone, toast, useAction } from '../ui'
import { onDemand, selectedUpdates, summarizeUpdates, type UpdateComponent, type UpdateNode } from './update-state'

const stepTone: Record<string, [Tone, string]> = { waiting: ['wait', 'Waiting'], running: ['wait', 'Running'], done: ['ok', 'Installed and verified'], failed: ['bad', 'Failed'], rolledback: ['warn', 'Rolled back'], skipped: ['off', 'Skipped'] }
const comp: Record<string, string> = { manager: 'Cluster manager', adguard: 'AdGuard Home', unbound: 'Unbound', keepalived: 'Keepalived', os: 'OS package updates', reboot: 'Restart operating system' }
const label = (c: UpdateComponent) => comp[c.key] ?? c.name ?? c.key

function Rollout({ p, names, stop }: { p: Any; names: Record<string, string>; stop?: () => void }) {
  const run = p.status === 'running'
  const steps: Any[] = p.steps ?? []
  const verified = steps.filter(s => s.status === 'done').length
  const remaining = steps.filter(s => s.status === 'waiting').length
  const active = steps.find(s => s.status === 'running')
  return <Section title={run ? 'Update in progress' : 'Last update'} about={`Started ${when(p.createdAt, true)} by ${p.createdBy}`} actions={stop && <Button small onClick={stop}>Stop after current step</Button>}>
    {run && <div class="mb-5">
      <div class="flex flex-wrap justify-between gap-2 mb-2"><span class="font-semibold">{active ? (names[active.node] ?? active.node) + ' — ' + (comp[active.component] ?? active.component) : 'Preparing next step'}</span><span class="mono">{verified} of {steps.length} verified</span></div>
      <progress class="block w-full h-2 rounded-full accent-accent" aria-label="Verified update steps" value={verified} max={Math.max(1, steps.length)} />
      <p class="hint mt-2">{remaining} waiting{active?.phase ? ' · ' + active.phase : ''}</p>
    </div>}
    {p.status === 'failed' && <Notice t="bad" title="The update stopped">{p.error}</Notice>}
    {p.status === 'cancelled' && <Notice t="off" title="The update was stopped by an administrator" />}
    {p.status === 'done' && <Notice t="ok" title="Every step was verified" />}
    <ol class="grid gap-2">{steps.map((s, i) => <li key={i} class="flex flex-wrap gap-x-4 gap-y-1 border-b border-line pb-2">
      <span class="w-6 text-dim">{i + 1}.</span><span class="font-semibold">{names[s.node] ?? s.node}</span>
      <span>{comp[s.component] ?? s.component} {!onDemand(s.component) && `${s.from} to ${s.to}`}</span>
      <State t={stepTone[s.status]?.[0] ?? 'off'}>{stepTone[s.status]?.[1] ?? s.status}</State>
      {s.log?.length > 0 && <details class="w-full pl-10" open={s.status === 'running' || s.status === 'failed'}><summary class="hint">Details</summary>{s.log.map((l: string, k: number) => <div key={k} class="mono text-dim [overflow-wrap:anywhere]">{l}</div>)}</details>}
    </li>)}</ol>
  </Section>
}

function InstalledVersions({ nodes }: { nodes: UpdateNode[] }) {
  return <Section title="Installed versions" flush>
    {!nodes.length ? <Empty>No node has answered.</Empty> : <table class="tbl"><thead><tr><th>Node</th><th>Component</th><th>Installed</th><th>Available</th><th>Source</th></tr></thead><tbody>
      {nodes.flatMap(n => !n.ok || !n.data?.length ? [<tr key={n.node}><td class="font-semibold">{n.name}</td><td colSpan={4}><State t="warn">No version data</State></td></tr>] :
        n.data.map((c, i) => <tr key={n.node + c.key}><td class="font-semibold">{i ? '' : n.name}</td><td>{label(c)}</td><td>{c.installed || 'Unknown'}</td><td>
          {onDemand(c.key) ? <State t={c.supported ? 'ok' : 'off'}>{c.supported ? 'Available on demand' : 'Unsupported'}</State> : c.update ? <State t="warn">{c.available}{!c.supported && ' · external update'}</State> : c.available && c.installed ? <State t="ok">Up to date</State> : <State t="off">Unknown</State>}
          {c.notes && <div class="hint">{c.notes}</div>}</td><td>{c.source}</td></tr>))}
    </tbody></table>}
  </Section>
}

export function Updates() {
  const q = useApi<Any>('/updates', ['update', 'cluster'], 5000)
  const connected = useLinked()
  const previousPlan = useRef<Any>(null)
  const [refreshing, setRefreshing] = useState(false)
  const [refreshNeeded, setRefreshNeeded] = useState(false)
  const refreshBusy = useRef(false)
  const refreshGeneration = useRef(0)

  useEffect(() => {
    if (q.data?.plan) previousPlan.current = q.data.plan
  }, [q.data])

  const reportedPlan = q.data?.plan
  const knownPlan = reportedPlan ?? previousPlan.current
  const running = knownPlan?.status === 'running'
  const incomplete = summarizeUpdates(q.data?.nodes ?? []).incomplete
  const missingPlan = !reportedPlan && !!previousPlan.current

  useEffect(() => {
    if (!connected || q.error || missingPlan) {
      setRefreshNeeded(true)
    }
  }, [connected, q.error, missingPlan])

  useEffect(() => {
    if (reportedPlan?.status === 'done' ||
        reportedPlan?.status === 'failed' ||
        reportedPlan?.status === 'cancelled') {
      setRefreshNeeded(true)
    }
  }, [reportedPlan?.id, reportedPlan?.status])

  useEffect(() => {
    if (!connected || running || !q.data) return
    if (!refreshNeeded && !incomplete) return
    const generation = ++refreshGeneration.current
    const refresh = async () => {
      if (refreshBusy.current || document.hidden) return
      refreshBusy.current = true
      setRefreshing(true)
      try {
        await api('GET', '/updates?refresh=1')
        if (generation !== refreshGeneration.current) return
        await q.reload()
        if (generation === refreshGeneration.current) setRefreshNeeded(false)
      } catch {
        // Keep the last known data and retry after recovery.
      } finally {
        refreshBusy.current = false
        setRefreshing(false)
      }
    }
    const timer = window.setInterval(() => void refresh(), 30000)
    void refresh()
    return () => {
      clearInterval(timer)
      refreshGeneration.current++
    }
  }, [connected, running, refreshNeeded, incomplete, !!q.data, q.reload])
  const [sel, setSel] = useState<string[] | null>(null)
  const [major, setMajor] = useState(false)
  const act = useAction()
  const requested = useLocation().query.get('tab')
  const tab = requested === 'installed' || requested === 'last' ? requested : 'overview'
  const navigate = (t: string) => go('/updates?tab=' + t, true)
  const admin = can('admin')
  return <Page title="Updates" about="Manage software releases and rolling node maintenance." actions={<Button disabled={!connected || running || refreshing} busy={act.busy || refreshing} onClick={() => void act.run(async () => { await api('GET', '/updates?refresh=1'); await q.reload() }, 'Checked the official sources')}>Check for updates</Button>}>
    <Problem text={act.error} />
    {(!connected || q.error || missingPlan) && <Notice t="warn" title="Waiting for current update status">The last known update information is retained. AGCM will recover the current status automatically when management connectivity returns.</Notice>}
    {connected && incomplete && !running && !refreshing && <Notice t="warn" title="Waiting for complete update inventory">Installation is disabled until the required installed versions and release sources are available. AGCM will check again automatically.</Notice>}
    {connected && refreshing && <Notice t="off" title="Refreshing installed versions">Checking the official release sources and current node versions.</Notice>}
    <Data q={q} skeleton="updates">{d => {
      const nodes: UpdateNode[] = d.nodes ?? []
      const names = Object.fromEntries(nodes.map(n => [n.node, n.name]))
      const p = d.plan ?? previousPlan.current, run = p?.status === 'running'
      const { options, targets, external, affected, incomplete } = summarizeUpdates(nodes)
      const keys = selectedUpdates(options, sel)
      const hasMajor = options.some(c => keys.includes(c.key) && c.major)
      const unavailable = nodes.filter(n => !n.ok)
      const canStart = admin && connected && !run && !refreshing && !refreshNeeded && !missingPlan && !q.error && !incomplete && !unavailable.length && nodes.length > 0 && keys.length > 0 && (!hasMajor || major)
      const pending = targets.length > 0
      const stop = run && connected && !missingPlan && !q.error && admin && !p.steps.some((s: Any) => s.status === 'running' && onDemand(s.component)) ? () => confirmThen({ title: 'Stop the rolling update?', body: 'The step that is running finishes. Remaining steps are not started.', action: 'Stop update', run: async () => { await api('POST', '/updates/cancel', {}); await q.reload() } }) : undefined
      const start = () => confirmThen({ title: 'Start the rolling update?', body: `${keys.map(k => comp[k] ?? k).join(', ')} on every node that needs it, one node at a time.`, action: 'Start update', run: async () => { await api('POST', '/updates/plan', { components: keys, allowMajor: major }); setSel(null); setMajor(false); navigate('overview'); toast('The update has started'); await q.reload() } })
      return <>
        <div class={'rounded-lg border px-5 py-5 mb-5 ' + (run || pending ? 'bg-tint border-accent/40' : 'panel')}>
          <div class="flex flex-wrap gap-4 items-start justify-between">
            <div class="flex gap-4 items-start min-w-0">
              <span class={'grid place-items-center rounded-lg size-12 shrink-0 ' + (run || pending ? 'bg-accent text-accentink' : 'bg-sunken text-dim')}><Glyph n="/updates" size={26}/></span>
              <div class="min-w-0" role="status"><h2 class="!text-xl">{run ? 'Updating your cluster' : incomplete || q.error ? 'Update status incomplete' : pending ? 'Updates available' : external.length ? 'External updates available' : 'Your cluster is up to date'}</h2>
                <p class="text-dim mt-1">{run ? 'Nodes are updated and verified one at a time.' : incomplete || q.error ? 'Waiting for a complete inventory from all nodes.' : pending ? `${plural(targets.length, 'component update')} available across ${plural(affected, 'node')}.` : external.length ? 'Some updates must be installed through their container or package manager.' : incomplete || q.error ? 'Not all installed versions or release sources could be checked.' : 'No new software versions were reported.'}</p>
              </div>
            </div>
            {tab !== 'overview' && (run || pending) && <Button kind="primary" onClick={() => navigate('overview')}>{run ? 'View progress' : 'Review updates'}</Button>}
            {tab === 'overview' && !run && pending && admin && <Button kind="primary" disabled={!canStart} busy={act.busy} onClick={start}>Install selected updates</Button>}
          </div>
          {!run && pending && <div class="mt-4 border-t border-accent/20 pt-3 grid gap-2">{targets.map(({ component: c, nodes: ns }) => <div key={c.key + ':' + c.available} class="flex flex-wrap justify-between items-center gap-x-4 gap-y-1"><div><span class="font-semibold">{label(c)} {c.available}</span><span class="text-dim ml-3">{ns.join(', ')}</span></div>{c.url && <a href={c.url} target="_blank" rel="noreferrer">Release notes</a>}</div>)}</div>}
        </div>
        <Tabs tabs={[['overview', 'Overview'], ['installed', 'Installed versions'], ['last', 'Last update']]} value={tab} onChange={navigate} />
        <Missing items={unavailable} />
        {tab === 'overview' && <>
          {run ? <Rollout p={p} names={names} stop={stop} /> : <>
            {p?.status === 'failed' && <Notice t="bad" title="The previous update failed" actions={<Button small onClick={() => navigate('last')}>View details</Button>}>{p.error}</Notice>}
            {external.length > 0 && <Notice t="warn" title="Updates managed outside AGCM">{external.map(({ component: c, nodes: ns }) => <div key={c.key + ':' + c.available}>{label(c)} {c.available} — {ns.join(', ')}</div>)}</Notice>}
            <Section title="Install updates" about="Choose what to install during the next rolling maintenance.">
              {options.length ? <div class="grid gap-3">
                {options.map(c => <Check key={c.key} label={onDemand(c.key) ? label(c) : `${label(c)} ${c.available}`} checked={keys.includes(c.key)} disabled={!admin} hint={<>{c.major && <State t="warn">A new major version. Read its release notes first. </State>}{onDemand(c.key) && c.notes}{c.url && <a href={c.url} target="_blank" rel="noreferrer">Release notes</a>}</>} onChange={v => setSel(v ? [...keys, c.key] : keys.filter(k => k !== c.key))} />)}
                {hasMajor && <Check label="Allow the major version change" checked={major} disabled={!admin} onChange={setMajor}/>}
                <details><summary class="hint">How rolling updates work</summary><p class="hint mt-2 max-w-[46rem]">For each node: back up, enter maintenance, move virtual addresses and leadership away, install, test DNS, compare the configuration, return to service. If a node fails, the update stops. OS package changes cannot be automatically rolled back. OS updates and restarts require at least two healthy DNS nodes.</p></details>
                {admin && !pending && <div><Button kind="primary" disabled={!canStart} busy={act.busy} onClick={start}>Start maintenance</Button></div>}
                {admin && unavailable.length > 0 && <p class="hint">All nodes must be reachable before starting an update.</p>}
              </div> : <p class="text-dim">No installable updates or maintenance actions were reported.</p>}
            </Section>
          </>}
          <p class="hint"><Link to="/settings?tab=general">Automatic checks and schedule</Link></p>
        </>}
        {tab === 'installed' && <><InstalledVersions nodes={nodes}/><p class="hint">AdGuard Home and Windows packages are verified against the checksums their authors publish. Linux packages are verified by the package manager.</p></>}
        {tab === 'last' && (run ? <Section title="Last update"><p>The current update has not finished yet.</p><Button class="mt-3" onClick={() => navigate('overview')}>View live progress</Button></Section> : p ? <Rollout p={p} names={names}/> : <Section title="Last update"><Empty>No update has run yet.</Empty></Section>)}
      </>
    }}</Data>
  </Page>
}
