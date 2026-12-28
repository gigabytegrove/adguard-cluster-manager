import { describe,linkReady } from './networks'
import { containsIPv4 } from './network-address'
import type { ComponentChildren } from 'preact'
import { useEffect, useRef, useState } from 'preact/hooks'
import { Any, api, can, policyID, ms, num, pct, plural, useApi, when } from '../lib'
import { Button, confirmThen, Data, Facts, Glyph, Link, Notice, Page, Section, State, toast } from '../ui'
import { eventTone, FlowMap, syncWords, totalsOf } from './shared'

const SLOTS = 60, STEP = 2000

// useLive counts real queries from the merged stream in two-second slots.
function useLive(networks: Any) {
  const nets=useRef(networks); nets.current=networks
  const [v, set] = useState<{ all: number[]; blocked: number[]; rate: Record<string, number>; subnet: Record<string,{queries:number;blocked:number;clients:number}> } | null>(null)
  const cur = useRef<{ a: number; b: number; n: Record<string, number>; rows: Map<string,{queries:number;blocked:number}> }>({ a: 0, b: 0, n: {}, rows:new Map() })
  useEffect(() => {
    let last: { a: number; b: number; n: Record<string, number>; rows: Map<string,{queries:number;blocked:number}> }[] = Array.from({ length: SLOTS }, () => ({ a: 0, b: 0, n: {}, rows:new Map() }))
    const es = new EventSource('/api/v1/queries/stream')
    es.addEventListener('query', e => { const q = JSON.parse((e as MessageEvent).data), c = cur.current; c.a++; if (q.decision === 'blocked') c.b++; c.n[q.node] = (c.n[q.node] ?? 0) + 1; const k=q.client||''; const key=c.rows.has(k)||c.rows.size<10000?k:''; const row=c.rows.get(key)??{queries:0,blocked:0};row.queries++;if(q.decision==='blocked')row.blocked++;c.rows.set(key,row) })
    const push = () => {
      last = [...last.slice(1), cur.current]; cur.current = { a: 0, b: 0, n: {}, rows:new Map() }
      const rate: Record<string, number> = {}
      for (const s of last.slice(-10)) for (const [k, n] of Object.entries(s.n)) rate[k] = (rate[k] ?? 0) + n / (10 * STEP / 1000)
      const groups: Record<string,{queries:number;blocked:number;clients:Set<string>}> = {}
      for(const s of last) for(const [client,row] of s.rows) {
        const n=Object.values(nets.current??{}).find((n:Any)=>containsIPv4(n.cidr,client)) as Any
        const k=n?.id||'unknown', g=groups[k]??={queries:0,blocked:0,clients:new Set<string>()}
        g.queries+=row.queries;g.blocked+=row.blocked;if(client)g.clients.add(client)
      }
      const subnet=Object.fromEntries(Object.entries(groups).map(([k,g])=>[k,{queries:g.queries,blocked:g.blocked,clients:g.clients.size}]))
      set({ all: last.map(s => s.a), blocked: last.map(s => s.b), rate,subnet })
    }
    push()
    const t = setInterval(push, STEP)
    return () => { es.close(); clearInterval(t) }
  }, [])
  return v
}

function Spark({ data, color }: { data: number[]; color: string }) {
  const max = Math.max(...data, 1), n = data.length, x = (i: number) => (i / Math.max(1, n - 1)) * 300, y = (v: number) => 62 - v / max * 54
  if (n < 2) return null
  // Smooth between points without overshooting them.
  let d = `M0 ${y(data[0]).toFixed(1)}`
  for (let i = 1; i < n; i++) { const m = (x(i - 1) + x(i)) / 2; d += `C${m.toFixed(1)} ${y(data[i - 1]).toFixed(1)} ${m.toFixed(1)} ${y(data[i]).toFixed(1)} ${x(i).toFixed(1)} ${y(data[i]).toFixed(1)}` }
  return <svg viewBox="0 0 300 64" preserveAspectRatio="none" class="absolute inset-x-0 bottom-0 w-full h-16" aria-hidden="true"><path d={d + 'V64H0Z'} fill={color} opacity=".16" /><path d={d} fill="none" stroke={color} stroke-width="2" vector-effect="non-scaling-stroke" /></svg>
}

function Stat({ icon, label, value, sub, data, color, to }: { icon: string; label: string; value: string; sub: ComponentChildren; data?: number[]; color: string; to: string }) {
  return <Link to={to} class="panel relative block overflow-hidden no-underline text-ink h-[10.6rem] px-4 sm:px-5 pt-4 transition-colors hover:border-accent">
    <span class="flex items-center gap-2 text-dim font-semibold"><span style={`color:${color}`}><Glyph n={icon} size={19} /></span>{label}</span>
    <span class="block text-[2.35rem] font-bold leading-none tracking-[-.025em] mt-2.5">{value}</span><span class="block text-dim text-[.93rem] mt-1.5 relative z-10">{sub}</span>
    {data && <Spark data={data} color={color} />}</Link>
}

const merge = (nodes: Any[], k: string) => { const m = new Map<string, number>(); for (const n of nodes) for (const o of n.live?.totals?.[k] ?? []) for (const [d, c] of Object.entries<number>(o)) m.set(d, (m.get(d) ?? 0) + c); return [...m].sort((a, b) => b[1] - a[1]).slice(0, 8) }
function Top({ title, rows, total, color, to, empty }: { title: string; rows: [string, number][]; total: number; color: string; to: (k: string) => string; empty: string }) {
  const max = rows[0]?.[1] ?? 1
  return <Section title={title}>{rows.length ? <ol class="grid gap-1">{rows.map(([k, n]) => <li key={k} class="relative rounded overflow-hidden"><span class="absolute inset-y-0 left-0 rounded" style={`width:${100 * n / max}%;background:${color};opacity:.14;transition:width .5s`} aria-hidden="true" /><Link to={to(k)} class="relative flex justify-between gap-3 px-2.5 py-1.5 no-underline text-ink hover:underline"><span class="mono truncate !text-[.95rem]">{k}</span><span class="whitespace-nowrap"><b class="font-bold">{num(n)}</b> <span class="text-dim">{pct(n, total)}</span></span></Link></li>)}</ol> : <p class="text-dim py-3">{empty}</p>}</Section>
}

export function Overview() {
  const q = useApi<Any>('/overview', ['cluster', 'config', 'sync', 'status', 'vip', 'event', 'update'], 30000)
  const cfg = useApi<Any>('/config', ['config'])
  const live = useLive(q.data?.networks)
  const prot = cfg.data?.sections?.protection
  const flip = () => { const on = !prot.value.enabled; const run = async () => { await api('POST', '/config', { base: { protection: prot.revision }, changes: { protection: { enabled: on } }, message: on ? 'Protection switched on' : 'Protection switched off' }); await cfg.reload(); toast(on ? 'Protection is on again' : 'Protection is off on all nodes in this policy', on ? 'ok' : 'warn') }; on ? run().catch(e => toast(e.message, 'bad')) : confirmThen({ title: 'Switch protection off on all nodes in this policy?', body: 'Ads, malware and blocked services become reachable until you switch it on again.', action: 'Switch off', danger: true, run }) }
  return <Page title="Overview" actions={prot && <div class={'flex items-center gap-3 rounded-lg border pl-4 pr-2 py-1.5 ' + (prot.value.enabled ? 'bg-tint border-accent/30' : 'bg-errtint border-err/40')}><State t={prot.value.enabled ? 'ok' : 'bad'}>{prot.value.enabled ? 'Protection is on' : 'Protection is off'}</State>{can('operator') && <Button small onClick={flip}>{prot.value.enabled ? 'Turn off' : 'Turn on'}</Button>}</div>}><Data q={q} skeleton="dashboard">{d => {
    const t = totalsOf(d.nodes), on = d.nodes.filter((n: Any) => n.online), withT = on.filter((n: Any) => n.live.totals)
    const behind = on.filter((n: Any) => n.live.sync.status !== 'synced'), res = on.filter((n: Any) => n.live.resolver.managed), updates = d.updates?.filter((u: Any) => u.update) ?? []
    const dnsBad = on.filter((n: Any) => !n.live.agh.dnsOk), units = withT[0]?.live.totals.time_units
    const series = (k: string) => { const l = withT.map((n: Any) => n.live.totals[k] as number[]), len = Math.min(...l.map((x: number[]) => x.length)); return l.length ? Array.from({ length: len }, (_, i) => l.reduce((a: number, x: number[]) => a + x[x.length - len + i], 0)) : [] }
    const period = withT[0] ? `last ${withT[0].live.totals.dns_queries.length} ${units}` : 'no data'
    const secs = d.events.items.filter((e: Any) => e.class === 'security'), ops = d.events.items.filter((e: Any) => e.class !== 'security').slice(0, 6)
    const perSec = live ? live.all.slice(-10).reduce((a, b) => a + b, 0) / 20 : 0
    return <>
      <Readiness key={d.cluster.id + ":" + policyID()} d={d} reload={q.reload}/>
      {dnsBad.map((n: Any) => <Notice key={n.id} t="bad" title={`DNS is not answering on ${n.name}`}>{n.live.agh.dnsError}. <Link to={'/nodes/' + n.id}>Open {n.name}</Link></Notice>)}
      {d.plan?.status === 'running' && <Notice t="wait" title="A rolling update is running"><Link to="/updates">Follow its progress</Link></Notice>}
      {d.pending > 0 && <Notice t="warn" title={`${plural(d.pending, 'change')} made directly in AdGuard Home ${d.pending > 1 ? 'are' : 'is'} waiting for review`} actions={<Link to="/sync?tab=review" class="btn btn-sm">Review now</Link>} />}
      <div class="grid grid-cols-2 xl:grid-cols-4 gap-3 sm:gap-4 mb-6">
        <Stat icon="/queries" label="DNS requests" value={num(t.queries)} sub={period} data={series('dns_queries')} color="var(--chart)" to="/queries" />
        <Stat icon="block" label="Blocked" value={num(t.blocked)} sub={`${pct(t.blocked, t.queries)} of all requests`} data={series('blocked_filtering')} color="var(--chart2)" to="/queries" />
        <Stat icon="clock" label="Average answer" value={t.queries ? ms(t.avg * 1e6) : '–'} sub={on.map((n: Any) => n.live.agh.dnsOk ? n.live.agh.dnsUs : 0).some(Boolean) ? `health check ${ms(Math.max(...on.map((n: Any) => n.live.agh.dnsUs)))} at most` : ''} color="var(--chart)" to="/nodes" />
        <Stat icon="/sync" label="Right now" value={perSec < 10 ? perSec.toFixed(1) : num(perSec)} sub="requests per second, last two minutes" data={live?.all} color="var(--leaf)" to="/queries" />
      </div>
      {t.missing.length > 0 && <p class="-mt-3 mb-5"><State t="warn">These figures do not include {t.missing.map((n: Any) => n.name).join(', ')}</State></p>}
      <FlowMap cluster={d.cluster} nodes={d.nodes} vips={d.vips} rate={live?.rate} />
      <Section title="DNS service addresses" actions={<Link to="/vips">Manage addresses</Link>} flush>
        {d.vips.length ? <table class="tbl"><thead><tr><th>Floating address</th><th>Current owner</th><th>Eligible members</th><th>State</th></tr></thead><tbody>{d.vips.map((x: Any) => <tr key={x.vip.id}><td class="mono font-semibold"><Link to="/vips">{x.vip.address.split('/')[0]}</Link><span class="block hint">{[x.vip.name,describe(d.networks?.[x.vip.networkId])].filter(Boolean).join(" · ")}</span></td><td>{x.owners.map((id: string) => d.nodes.find((n: Any) => n.id === id)?.name ?? id).join(', ') || 'None'}</td><td>{x.vip.members.length}{x.vip.autoMembers ? ' · automatic' : ''}</td><td><State t={!x.vip.enabled ? 'off' : x.owners.length === 1 && !x.duplicate ? 'ok' : 'bad'}>{!x.vip.enabled ? 'Disabled' : x.owners.length === 1 && !x.duplicate ? 'Assigned' : x.owners.length > 1 || x.duplicate ? 'Conflicting ownership' : 'Unassigned'}</State></td></tr>)}</tbody></table> : <p class="px-5 py-4 text-dim">No floating addresses configured. <Link to="/vips">Add DNS service addresses</Link> on your network.</p>}
      </Section>
      {Object.keys(d.networks??{}).length>0 && <Section title="Service network activity" about="Last two minutes of received query events (up to 10,000 distinct client addresses per two-second slot; excess clients are counted as unknown), classified by current IPv4 client subnet. Unknown includes unconfigured subnets, IPv6 and unavailable client addresses; this is not ingress-interface or historical attribution." flush>
        <div class="overflow-x-auto"><table class="tbl"><thead><tr><th>Service network</th><th>Fixed links ready</th><th>VIPs assigned</th><th class="num">Queries</th><th class="num">Blocked</th><th class="num">Clients</th></tr></thead><tbody>
        {Object.values(d.networks).map((n:Any)=>{
          const links=Object.entries(n.links), ready=links.filter(([id,b])=>linkReady(d.nodes.find((node:Any)=>node.id===id),n,b)).length
          const vips=d.vips.filter((v:Any)=>v.vip.networkId===n.id&&v.vip.enabled), stat=live?.subnet[n.id]
          return <tr key={n.id}><td><Link to="/vips">{describe(n)}</Link></td><td>{ready}/{links.length}</td><td>{vips.filter((v:Any)=>v.owners.length===1&&!v.duplicate).length}/{vips.length}</td><td class="num">{stat?.queries??0}</td><td class="num">{stat?.blocked??0}</td><td class="num">{stat?.clients??0}</td></tr>
        })}
        <tr><td>Unknown / other subnet</td><td>–</td><td>–</td><td class="num">{live?.subnet.unknown?.queries??0}</td><td class="num">{live?.subnet.unknown?.blocked??0}</td><td class="num">{live?.subnet.unknown?.clients??0}</td></tr>
        </tbody></table></div>
      </Section>}
      <div class="grid lg:grid-cols-3 gap-x-5">
        <Top title="Most requested" rows={merge(withT, 'top_queried_domains')} total={t.queries} color="var(--chart)" to={k => '/queries?domain=' + k} empty="No requests yet. Point a device at one of the cluster addresses." />
        <Top title="Most blocked" rows={merge(withT, 'top_blocked_domains')} total={t.blocked} color="var(--chart2)" to={k => '/queries?domain=' + k} empty="Nothing has been blocked yet." />
        <Top title="Busiest clients" rows={merge(withT, 'top_clients')} total={t.queries} color="var(--leaf)" to={k => '/queries?client=' + k} empty="No clients yet." />
      </div>
      <div class="grid lg:grid-cols-3 gap-x-5 items-start">
        <Section title="Condition"><Facts cols={1} items={[
          ['Configuration', behind.length ? <State t={syncWords[behind[0].live.sync.status]?.[0] ?? 'warn'}>{behind.map((n: Any) => n.name + ': ' + (syncWords[n.live.sync.status]?.[1] ?? n.live.sync.status).toLowerCase()).join(', ')}</State> : <State t="ok">In sync, revision {d.cluster.revision}</State>],
          ['Recursive resolvers', res.length ? <State t={res.every((n: Any) => n.live.resolver.ok) ? 'ok' : 'bad'}>{res.filter((n: Any) => n.live.resolver.ok).length} of {res.length} answering</State> : 'not managed'],
          ['Virtual addresses', d.vips.length ? <State t={d.vips.every((v: Any) => v.owners.length === 1) ? 'ok' : 'bad'}>{d.vips.filter((v: Any) => v.owners.length === 1).length} of {d.vips.length} held</State> : <Link to="/vips">none configured</Link>],
          ['Updates', updates.length ? <Link to="/updates">{plural(updates.length, 'component')} can be updated</Link> : 'none found'], ['Leader', d.nodes.find((n: Any) => n.leader)?.name ?? 'none']]} /></Section>
        <div class="lg:col-span-2 grid xl:grid-cols-2 gap-x-5 items-start"><Section title="Cluster events" flush actions={<Link to="/history?tab=events">All events</Link>}><EventTable brief items={ops} empty="Nothing has happened since the cluster was created." /></Section>
          <Section title="Security events" flush actions={<Link to="/security">Security</Link>}><EventTable brief items={secs.slice(0, 6)} empty="No threats, tunnels or DNSSEC failures were seen." /></Section></div>
      </div>
    </>
  }}</Data></Page>
}

export function EventTable({ items, empty, names, brief }: { items: Any[]; empty: string; brief?: boolean; names?: Record<string, string> }) {
  if (!items.length) return <p class="px-5 py-6 text-dim">{empty}</p>
  return <table class="tbl"><tbody>{items.map(e => <tr key={e.id}><td class="!pr-0 whitespace-nowrap text-dim w-px">{when(e.ts)}</td><td><State t={eventTone(e.severity)}><span class="text-ink">{e.title}</span></State>{e.detail && <p class={'hint pl-[1.5rem] [overflow-wrap:anywhere] ' + (brief ? 'line-clamp-1' : '')} title={brief ? e.detail : undefined}>{e.detail}</p>}</td>{names && <td class="whitespace-nowrap">{names[e.node] ?? (Object.keys(names).length ? 'Former node' : '')}</td>}</tr>)}</tbody></table>
}



function Readiness({d, reload}: {d:Any; reload:()=>unknown}) {
 const key='agcm-readiness-'+d.cluster.id+'-'+policyID()
 const [tested,setTested]=useState(()=>{try{return localStorage.getItem(key+'-tested')==='yes'}catch{return false}})
 const [hidden,setHidden]=useState(()=>{try{return localStorage.getItem(key)==='hidden'}catch{return false}})
 const [saved,setSaved]=useState(false)
 const [busy,setBusy]=useState(false)
 const attempted=useRef(false)
 const nodes=d.nodes.filter((n:Any)=>(n.policyId||'default')===policyID())
 const vips=d.vips.filter((v:Any)=>(v.vip.policyId||'default')===policyID()&&v.vip.enabled)
 const ready=vips.filter((v:Any)=>v.owners.length===1&&!v.duplicate)
 const steps=[
  {done:nodes.length>0,to:'/nodes',label:'Install a DNS node'},
  {done:nodes.some((n:Any)=>n.online&&n.live?.agh.dnsOk),to:'/nodes',label:'Verify DNS resolution'},
  {done:nodes.length>=2,to:'/nodes',label:'Add a second DNS node for redundancy'},
  {done:d.cluster.voters>=3,to:'/cluster',label:'Use three voters for configuration availability'},
  {done:ready.length>=2,to:'/vips',label:'Configure two working floating DNS addresses'},
  {done:tested,to:'/vips?tab=history',label:'Test failover and DNS from a client'}
 ]
 const complete=steps.every(s=>s.done)
 const allowed=complete&&d.setupCompletionReady&&can('admin')
 const save=async()=>{
  if(busy||saved||d.setupCompleted||!allowed)return
  setBusy(true)
  try{
   await api('POST','/setup/complete',{})
   setSaved(true)
   try{localStorage.removeItem(key);localStorage.removeItem(key+'-tested')}catch{}
   toast('Setup completed across the cluster','ok')
   await reload()
  }catch(e){
   toast(e instanceof Error?e.message:String(e),'bad')
  }finally{setBusy(false)}
 }
 useEffect(()=>{
  if(allowed&&!saved&&!d.setupCompleted&&!attempted.current){
   attempted.current=true
   void save()
  }
 },[allowed,saved,d.setupCompleted])
 if(d.setupCompleted||saved)return null
 if(hidden&&!complete)return <div class="mb-4"><button class="hint underline" onClick={()=>{try{localStorage.removeItem(key)}catch{};setHidden(false)}}>Show setup checklist</button></div>
 return <Section title="Get your DNS service ready" about="A single node works on its own. Add redundancy when you are ready." actions={!complete&&<Button small onClick={()=>{try{localStorage.setItem(key,'hidden')}catch{};setHidden(true)}}>Dismiss</Button>}>
  <div class="grid sm:grid-cols-2 gap-2">{steps.map(s=><Link key={s.label} to={s.to} class="flex items-center gap-2 py-1.5"><State t={s.done?'ok':'wait'}>{s.done?'Done':'Next'}</State> {s.label}</Link>)}</div>
  <div class="mt-3 flex flex-wrap gap-2">
   <Button small onClick={()=>{try{localStorage.setItem(key+'-tested',tested?'no':'yes')}catch{};setTested(!tested)}}>{tested?'Clear failover confirmation':'I have tested client DNS and failover'}</Button>
   {allowed&&<Button small onClick={()=>void save()}>{busy?'Saving completion…':'Complete setup'}</Button>}
  </div>
  {complete&&!d.setupCompletionReady&&<p class="hint mt-3">Setup is ready. Completion will be shared after every cluster member is upgraded.</p>}
  {complete&&d.setupCompletionReady&&!can('admin')&&<p class="hint mt-3">An administrator must confirm cluster-wide setup completion.</p>}
  <p class="hint mt-3">Before changing DHCP, test both service addresses over UDP and TCP. Controlled failover is a separate manual test.</p>
 </Section>
}
