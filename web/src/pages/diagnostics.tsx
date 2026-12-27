import { useEffect, useRef, useState } from 'preact/hooks'
import { Any, api, can, ms, plural, useApi, go, useLocation, when } from '../lib'
import { Button, Check, Empty, Input, Notice, Page, Problem, Section, Select, State, Tabs, Tone, useAction } from '../ui'

const tones: Record<string, [Tone, string]> = { pass: ['ok', 'Passed'], warn: ['warn', 'Attention'], fail: ['bad', 'Failed'], skip: ['off', 'Not checked'] }

export function Diagnostics() {
  const tab = useLocation().query.get('tab')==='lookup' ? 'lookup' : 'checks'
  const nodes = useApi<Any[]>('/nodes'), vips = useApi<Any>('/vips')
  const [r, setR] = useState<Any>(null)
  const [f, set] = useState({ node: '', name: 'example.com', type: 'A', net: 'udp', target: 'adguard', dnssec: false })
  const [ans, setAns] = useState<Any[] | null>(null)
  const run = useAction(), look = useAction(), series = useAction()
  const [rounds, setRounds] = useState('30')
  const [sample, setSample] = useState<{ label: string; requested: number; completed: number; stopped: boolean; rows: Any[] } | null>(null)
  const controller = useRef<AbortController | null>(null)
  useEffect(() => () => controller.current?.abort(), [])
  const repeat = async () => {
    const abort = new AbortController()
    controller.current = abort
    const requested = Number(rounds)
    const request = { ...f }
    const label = request.name + ' · ' + request.type + ' · ' + request.net.toUpperCase() + ' · ' + request.target
    const rows: Any[] = []
    let completed = 0
    setSample({ label, requested, completed, stopped: false, rows: [] })
    try {
      for (let i = 0; i < requested && !abort.signal.aborted; i++) {
        const at = Date.now()
        const result = await api<Any[]>('POST', '/diagnostics/lookup', request, {}, abort.signal)
        if (abort.signal.aborted) break
        rows.push(...result.map(a => ({ ...a, round: i + 1, at })))
        completed++
        setSample({ label, requested, completed, stopped: false, rows: [...rows] })
        if (completed < requested) await new Promise<void>(resolve => setTimeout(resolve, 1000))
      }
    } catch (e) {
      if (!abort.signal.aborted) throw e
    } finally {
      setSample({ label, requested, completed, stopped: abort.signal.aborted, rows: [...rows] })
      controller.current = null
    }
  }
  const results = new Map<string, Any[]>()
  for (const row of sample?.rows ?? []) {
    const key = row.node
    const rows = results.get(key) ?? []
    rows.push(row)
    results.set(key, rows)
  }
  const all = r?.nodes.flatMap((n: Any) => n.data ?? []) ?? [], bad = all.filter((c: Any) => c.status === 'fail').length + (r?.nodes.filter((n: Any) => !n.ok).length ?? 0)
  const groups = [...new Set<string>(all.map((c: Any) => c.group))]
  if (!can('operator')) return <Page title="Diagnostics"><div class="panel"><Empty>Operators and administrators can run diagnostics.</Empty></div></Page>
  return <Page title="Diagnostics" actions={<>{can('admin') && <a class="btn" href="/api/v1/diagnostics/bundle" download>Download diagnostic bundle</a>}{tab==='checks' && <Button kind="primary" busy={run.busy} onClick={() => void run.run(async () => setR(await api('POST', '/diagnostics/run', {})))}>{run.busy ? 'Checking every node…' : 'Check every node'}</Button>}{series.busy && tab!=='lookup' && <Button onClick={()=>go('/diagnostics?tab=lookup',true)}>View running DNS checks</Button>}</>}>
    <Tabs tabs={[['checks','Cluster checks'],['lookup','DNS lookup & repeated checks']]} value={tab} onChange={t=>go('/diagnostics?tab='+t,true)}/>
    {run.busy && tab!=='checks' && <Notice t="wait" title="Cluster checks are running"><Button onClick={()=>go('/diagnostics?tab=checks',true)}>View checks</Button></Notice>}
    {tab==='checks' && <><Problem text={run.error} />
    {r && <><Notice t={bad ? 'bad' : 'ok'} title={bad ? `${plural(bad, 'check')} failed` : 'Every check that could run has passed'}>Finished at {when(r.at, true)}.</Notice>
      <Section title="Results" flush><table class="tbl"><thead><tr><th>Check</th>{r.nodes.map((n: Any) => <th key={n.node}>{n.name}</th>)}</tr></thead><tbody>{r.nodes.some((n: Any) => !n.ok) && <tr><td>Node answers</td>{r.nodes.map((n: Any) => <td key={n.node}>{n.ok ? <State t="ok">Yes</State> : <State t="bad">{n.error}</State>}</td>)}</tr>}
        {groups.flatMap(g => [<tr key={g}><td colSpan={r.nodes.length + 1} class="bg-sunken font-semibold">{g}</td></tr>, ...[...new Set<string>(all.filter((c: Any) => c.group === g).map((c: Any) => c.name))].map(k => <tr key={g + k}><td>{k}</td>{r.nodes.map((n: Any) => { const c = n.data?.find((x: Any) => x.group === g && x.name === k); return <td key={n.node}>{c ? <><State t={tones[c.status][0]}>{tones[c.status][1]}</State><div class="hint [overflow-wrap:anywhere]">{c.detail}</div></> : ''}</td> })}</tr>)])}</tbody></table></Section></>}
    {!r && !run.busy && <div class="panel mb-6"><Empty>The check tests DNS over UDP and TCP, recursion, DNSSEC, virtual addresses, connections between nodes, certificates, ports, clocks and configuration on every node. It changes nothing.</Empty></div>}
    </>}
    {tab==='lookup' && <Section title="Look up a name" about="Ask one or all nodes directly, to compare their answers."><form class="grid sm:grid-cols-2 lg:grid-cols-6 gap-4 items-end" onSubmit={e => { e.preventDefault(); void look.run(async () => setAns(await api('POST', '/diagnostics/lookup', f))) }}>
      <div class="lg:col-span-2"><Input label="Name" mono required value={f.name} onChange={name => set({ ...f, name })} /></div><Select label="Type" value={f.type} onChange={type => set({ ...f, type })} options={['A', 'AAAA', 'CNAME', 'MX', 'NS', 'TXT', 'SOA', 'SRV', 'PTR', 'CAA', 'DS', 'DNSKEY', 'HTTPS'].map(t => [t, t])} /><Select label="Over" value={f.net} onChange={net => set({ ...f, net })} options={[['udp', 'UDP'], ['tcp', 'TCP']]} />
      <Select label="Ask" value={f.target} onChange={target => set({ ...f, target })} options={[['adguard', 'AdGuard Home'], ['resolver', 'Recursive resolver'], ...(vips.data?.vips ?? []).map((v: Any) => [v.vip.id, 'Virtual ' + v.vip.address.split('/')[0]] as [string, string])]} /><Select label="From" value={f.node} onChange={node => set({ ...f, node })} options={[['', 'Every node'], ...(nodes.data ?? []).map(n => [n.id, n.name] as [string, string])]} />
      <Check label="Show signatures" checked={f.dnssec} onChange={dnssec => set({ ...f, dnssec })} /><div><Button type="submit" kind="primary" busy={look.busy} disabled={series.busy}>Look up</Button></div></form><Problem text={look.error} />
      <div class="mt-5 border-t border-line pt-4"><h3 class="mb-1">Repeated DNS checks</h3><p class="hint mb-3">Repeat the selected lookup from the selected nodes once per round, with a one-second pause after each round. This tests actual DNS responses, not ping. Cached answers can affect results; UDP may fall back to TCP for truncated answers.</p>
        <div class="flex flex-wrap items-end gap-3"><Select label="Rounds" value={rounds} disabled={series.busy} onChange={setRounds} options={[['10', '10'], ['30', '30'], ['120', '120']]} />
          <Button busy={series.busy} disabled={look.busy || !f.name.trim()} onClick={() => void series.run(repeat)}>Start repeated checks</Button>{series.busy && <Button onClick={() => controller.current?.abort()}>Stop</Button>}</div>
        <Problem text={series.error} />
        {sample && <div class="mt-3"><p class="hint" role="status">{sample.label} — {sample.completed} of {sample.requested} rounds {sample.stopped ? '· stopped' : series.busy ? '· running' : sample.completed < sample.requested ? '· incomplete' : '· finished'}</p>
          {results.size > 0 && <div class="overflow-x-auto mt-2"><table class="tbl"><thead><tr><th>Node</th><th class="num">Samples</th><th class="num">NOERROR with answers</th><th class="num">NOERROR without answers</th><th class="num">Other DNS replies</th><th class="num">No reply / error</th><th class="num">Average reply</th><th class="num">Slowest reply</th></tr></thead><tbody>{[...results].map(([key, rows]) => {
            const responses = rows.filter(a => a.ok && !a.data?.error && a.data?.rcode)
            const positive = responses.filter(a => a.data.rcode === 'NOERROR' && a.data.answers?.length > 0).length
            const empty = responses.filter(a => a.data.rcode === 'NOERROR' && !a.data.answers?.length).length
            const failures = rows.length - responses.length
            const times = responses.map(a => Number(a.data.us))
            return <tr key={key}><td>{rows[0].name}</td><td class="num">{rows.length}</td><td class="num">{positive}</td><td class="num">{empty}</td><td class="num">{responses.length - positive - empty}</td><td class="num">{failures ? <State t="bad">{failures}</State> : '0'}</td><td class="num">{times.length ? ms(times.reduce((x, y) => x + y, 0) / times.length) : '—'}</td><td class="num">{times.length ? ms(Math.max(...times)) : '—'}</td></tr>
          })}</tbody></table></div>}
          {sample.rows.some(a => !a.ok || a.data?.error || a.data?.rcode !== 'NOERROR' || !a.data?.answers?.length) && <details class="mt-3"><summary>Replies needing inspection</summary><div class="overflow-x-auto max-h-80"><table class="tbl"><thead><tr><th>Round</th><th>Time</th><th>Node</th><th>Result</th></tr></thead><tbody>{sample.rows.filter(a => !a.ok || a.data?.error || a.data?.rcode !== 'NOERROR' || !a.data?.answers?.length).map(a => <tr key={a.round + ':' + a.node}><td>{a.round}</td><td>{when(a.at, true)}</td><td>{a.name}</td><td>{a.error || a.data?.error || (a.data?.rcode === 'NOERROR' ? 'NOERROR, no records' : a.data?.rcode || 'No result')}</td></tr>)}</tbody></table></div></details>}
        </div>}
      </div>
      {ans && <table class="tbl mt-4"><thead><tr><th>Node</th><th>Result</th><th>Answer</th><th class="num">Time</th></tr></thead><tbody>{ans.map(a => <tr key={a.node}><td class="font-semibold">{a.name}</td><td>{!a.ok ? <State t="bad">{a.error}</State> : a.data.error ? <State t="bad">{a.data.error}</State> : <><State t={a.data.ok ? 'ok' : 'warn'}>{a.data.rcode}</State>{a.data.authenticated && <div class="hint">DNSSEC validated</div>}</>}</td><td class="mono">{a.data?.answers?.map((x: string) => <div key={x}>{x}</div>)}</td><td class="num">{a.ok ? ms(a.data.us) : ''}</td></tr>)}</tbody></table>}</Section>}
  </Page>
}

