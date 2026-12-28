import { LoadingSkeleton } from '../skeleton'
import { useClientNetwork } from './networks'
import { useEffect, useRef, useState } from 'preact/hooks'
import { Any, api, can, ms, num, useApi, when } from '../lib'
import { Button, Dialog, Empty, Facts, Icon, Input, Json, Missing, Page, Select, State } from '../ui'
import { Classify } from './filtering'

const reasons: Record<string, string> = { NotFilteredNotFound: 'No rule matched', NotFilteredWhiteList: 'Allowed by a rule', NotFilteredError: 'Filtering error', FilteredBlackList: 'Blocked by a list or rule', FilteredSafeBrowsing: 'Blocked as malware or phishing', FilteredParental: 'Blocked as adult content', FilteredInvalid: 'Invalid request', FilteredSafeSearch: 'Safe search', FilteredBlockedService: 'Blocked service', Rewrite: 'DNS rewrite', RewriteEtcHosts: 'Hosts file', RewriteRule: 'Rewrite rule' }
const cats: Record<string, string> = { ads: 'Ads and tracking', malware: 'Malware', phishing: 'Phishing and scams', iot: 'Device telemetry', bypass: 'DNS bypass', abuse: 'Often abused', adult: 'Adult content', service: 'Blocked service', safesearch: 'Safe search', custom: 'Custom rule' }
const blank = { node: '', client: '', domain: '', type: '', decision: '', rcode: '', category: '', from: '', to: '' }

export function Queries() {
  const net=useClientNetwork()
  const nodes = useApi<Any[]>('/nodes')
  const [f, setF] = useState(() => { const p = new URLSearchParams(location.search); return { ...blank, domain: p.get('domain') ?? '', client: p.get('client') ?? '' } })
  const [live, setLive] = useState(true)
  const [paused, setPaused] = useState(false)
  const [rows, setRows] = useState<Any[]>([])
  const [held, setHeld] = useState(0)
  const [links, setLinks] = useState<Record<string, { ok: boolean; error?: string }>>({})
  const [missing, setMissing] = useState<Any[]>([])
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [more, setMore] = useState(false)
  const [pick, setPick] = useState<Any>(null)
  const ref = useRef({ paused, f }); ref.current = { paused, f }
  const buf = useRef<Any[]>([])
  const name = Object.fromEntries((nodes.data ?? []).map(n => [n.id, n.name]))

  const qs = (before = 0) => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries(f)) if (v) p.set(k, k === 'from' || k === 'to' ? String(new Date(v).getTime()) : v)
    if (before) p.set('before', String(before))
    return p
  }
  const load = async (before = 0) => {
    setBusy(true); setError('')
    try {
      const d = await api<Any>('GET', '/queries?' + qs(before))
      setRows(r => before ? [...r, ...d.items] : d.items); setMissing(d.missing); setMore(d.items.length >= 200)
    } catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  useEffect(() => { const t = setTimeout(() => void load(), 250); buf.current = []; setHeld(0); return () => clearTimeout(t) }, [JSON.stringify(f)])

  const match = (q: Any) => {
    const f = ref.current.f, has = (a: string, b: string) => (a ?? '').toLowerCase().includes(b.toLowerCase())
    return (!f.node || q.node === f.node) && (!f.client || has(q.client, f.client) || has(q.clientName, f.client)) && (!f.domain || has(q.domain, f.domain)) && (!f.type || q.type === f.type) && (!f.decision || q.decision === f.decision) && (!f.rcode || q.rcode === f.rcode) && (!f.category || q.category === f.category) && !f.to
  }
  useEffect(() => {
    if (!live) return
    const es = new EventSource('/api/v1/queries/stream')
    es.addEventListener('query', e => { const q = JSON.parse((e as MessageEvent).data); if (match(q)) { buf.current.push(q); if (buf.current.length > 2000) buf.current.shift() } })
    es.addEventListener('node', e => { const n = JSON.parse((e as MessageEvent).data); setLinks(l => ({ ...l, [n.node]: { ok: n.connected, error: n.error } })) })
    es.onerror = () => setLinks({})
    const t = setInterval(() => {
      if (!buf.current.length) return
      if (ref.current.paused) { setHeld(buf.current.length); return }
      const add = buf.current.splice(0); setHeld(0)
      setRows(r => { const seen = new Set(r.slice(0, 400).map(x => x.node + x.id)); return [...add.filter(x => !seen.has(x.node + x.id)), ...r].sort((a, b) => b.ts - a.ts).slice(0, 1000) })
    }, 500)
    return () => { es.close(); clearInterval(t) }
  }, [live])

  const down = Object.entries(links).filter(([, v]) => !v.ok)
  const exp = (format: string) => { const p = qs(); p.set('format', format); location.href = '/api/v1/queries/export?' + p }
  const set = (k: keyof typeof blank) => (v: string) => setF({ ...f, [k]: v })
  return <Page title="Live queries" about="DNS requests from every node, newest first." actions={<>
    {live ? <Button onClick={() => setPaused(!paused)}><Icon n={paused ? 'play' : 'pause'} />{paused ? `Resume${held ? `, ${num(held)} waiting` : ''}` : 'Pause'}</Button> : null}
    <Button onClick={() => exp('csv')}>Export CSV</Button><Button onClick={() => exp('json')}>Export JSON</Button></>}>
    <form class="panel p-4 grid grid-cols-2 md:grid-cols-4 xl:grid-cols-8 gap-3 mb-4" onSubmit={e => e.preventDefault()} aria-label="Filters">
      {net.filter}<Input label="Domain" value={f.domain} onChange={set('domain')} /><Input label="Client" value={f.client} onChange={set('client')} />
      <Select label="Node" value={f.node} onChange={set('node')} options={[['', 'All'], ...(nodes.data ?? []).map(n => [n.id, n.name] as [string, string])]} />
      <Select label="Decision" value={f.decision} onChange={set('decision')} options={[['', 'All'], ['allowed', 'Allowed'], ['blocked', 'Blocked'], ['rewritten', 'Rewritten']]} />
      <Select label="Type" value={f.type} onChange={set('type')} options={['', 'A', 'AAAA', 'HTTPS', 'SVCB', 'CNAME', 'MX', 'TXT', 'PTR', 'SRV', 'NS', 'SOA', 'ANY'].map(x => [x, x || 'All'])} />
      <Select label="Response" value={f.rcode} onChange={set('rcode')} options={['', 'NOERROR', 'NXDOMAIN', 'SERVFAIL', 'REFUSED'].map(x => [x, x || 'All'])} />
      <Select label="Category" value={f.category} onChange={set('category')} options={[['', 'All'], ...Object.entries(cats) as [string, string][]]} />
      <div class="flex items-end"><Button disabled={JSON.stringify(f) === JSON.stringify(blank)} onClick={() => setF(blank)}>Clear</Button></div>
      <Input label="From" type="datetime-local" value={f.from} onChange={set('from')} /><Input label="To" type="datetime-local" value={f.to} onChange={set('to')} />
    </form>
    <p class="mb-3 flex flex-wrap gap-x-5 gap-y-1" role="status">{!live ? null : f.to ? <State t="off">An end time is set, so new requests are not added</State> : paused ? <State t="off">Paused</State> : <State t="ok">Following {Object.values(links).filter(x => x.ok).length} of {nodes.data?.length ?? 0} nodes</State>}
      {down.map(([k]) => <State key={k} t="warn">No live data from {name[k] ?? k}</State>)}</p>
    <Missing items={missing} />
    {error && <p class="text-err mb-3" role="alert">{error}</p>}
    <div class="panel overflow-x-auto"><table class="tbl"><thead><tr><th>Time</th><th>Domain</th><th>Decision</th><th>Client</th><th>Node</th><th>Response</th><th class="num">Duration</th></tr></thead><tbody>
      {rows.filter(q=>net.match(q.client)).map(q => <tr key={q.node + q.id} data-link onClick={() => setPick(q)}>
        <td class="whitespace-nowrap">{when(q.ts, true)}</td>
        <td class="min-w-52"><button class="mono text-left font-semibold" onClick={e => { e.stopPropagation(); setPick(q) }}>{q.domain || '.'}</button> <span class="hint">{q.type}</span></td>
        <td class="min-w-40">{q.decision === 'blocked' ? <><State t="bad">Blocked</State><div class="hint">{cats[q.category] ?? q.category}{q.list ? ', ' + q.list : ''}</div></> : q.decision === 'rewritten' ? <State t="off">Rewritten</State> : <State t="ok">Allowed</State>}</td>
        <td class="mono">{q.clientName || q.client}{net.label(q.client)}{q.clientName && <div class="hint">{q.client}</div>}</td><td>{name[q.node] ?? ''}</td>
        <td>{q.rcode}{q.cached && <div class="hint">from cache</div>}</td><td class="num whitespace-nowrap">{ms(q.us)}</td></tr>)}</tbody></table>
      {!rows.length && !busy && <Empty>No requests match. {JSON.stringify(f) === JSON.stringify(blank) ? 'Point a device at one of the cluster addresses to see its lookups here.' : 'Try fewer filters.'}</Empty>}
      {busy && !rows.length && <LoadingSkeleton kind="table" label="Loading DNS queries" />}</div>
    {more && rows.length > 0 && <div class="mt-3"><Button busy={busy} onClick={() => { setPaused(true); void load(rows[rows.length - 1].ts) }}>Load older requests</Button></div>}
    {pick && <Dialog title={pick.domain || '.'} wide onClose={() => setPick(null)}>
      <Facts items={[['Time', when(pick.ts, true)], ['Node', name[pick.node] ?? pick.node], ['Client', <span class="mono">{pick.client}</span>], ['Client name', pick.clientName || 'none'], ['Type', pick.type], ['Response', pick.rcode], ['Decision', reasons[pick.reason] ?? pick.reason], ['Category', cats[pick.category] ?? 'none'], ['Rule', pick.rule ? <span class="mono">{pick.rule}</span> : 'none'], ['List', pick.list || 'none'], ['Duration', ms(pick.us)], ['Answered from cache', pick.cached ? 'yes' : 'no'], ['Upstream', pick.upstream ? <span class="mono">{pick.upstream}</span> : 'not reported'], ['DNSSEC validated', pick.dnssec ? 'yes' : 'no'], ['Protocol', pick.proto || 'plain DNS']]} />
      {can('operator') && nodes.data?.some(n => n.id === pick.node) && <Classify key={pick.node + ':' + (nodes.data.find(n => n.id === pick.node)?.policyId || 'default')} domain={pick.domain} policy={nodes.data.find(n => n.id === pick.node)?.policyId || 'default'} onDone={() => setPick(null)} />}
      <details><summary class="font-medium">Raw record</summary><div class="mt-2"><Json text={JSON.stringify(pick)} /></div></details>
    </Dialog>}
  </Page>
}
