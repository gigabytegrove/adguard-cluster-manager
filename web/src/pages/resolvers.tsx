import { appendCustom, moveAddress, toggleAddresses } from './resolver-list'
import { useEffect, useRef, useState } from 'preact/hooks'
import { Any, api, can, policyID, ms, num, pct, span, useApi, go, useLocation } from '../lib'
import { Area, Button, Check, confirmThen, Data, Empty, Icon, Input, Notice, NumberInput, Page, Problem, Section, Select, State, Tabs, useAction } from '../ui'
import { Overridden, SaveBar, useSection } from './config'

// Provider addresses are published by the operators; presets only edit a
// draft. No provider is selected or contacted on installation or page load.
const providers = [
  { id: 'cloudflare', name: 'Cloudflare', detail: 'No content filtering', ips: ['1.1.1.1', '1.0.0.1'], ipv6: ['2606:4700:4700::1111', '2606:4700:4700::1001'], tls: 'one.one.one.one', doh: 'https://cloudflare-dns.com/dns-query', docs: 'https://developers.cloudflare.com/1.1.1.1/ip-addresses/' },
  { id: 'google', name: 'Google Public DNS', detail: 'General-purpose DNS', ips: ['8.8.8.8', '8.8.4.4'], ipv6: ['2001:4860:4860::8888', '2001:4860:4860::8844'], tls: 'dns.google', doh: 'https://dns.google/dns-query', docs: 'https://developers.google.com/speed/public-dns' },
  { id: 'quad9', name: 'Quad9 Secure', detail: 'Additional threat blocking upstream', ips: ['9.9.9.9', '149.112.112.112'], ipv6: ['2620:fe::fe', '2620:fe::9'], tls: 'dns.quad9.net', doh: 'https://dns.quad9.net/dns-query', docs: 'https://docs.quad9.net/services/' },
  { id: 'quad9-unfiltered', name: 'Quad9 Unfiltered', detail: 'No threat blocking upstream', ips: ['9.9.9.10', '149.112.112.10'], ipv6: ['2620:fe::10', '2620:fe::fe:10'], tls: 'dns10.quad9.net', doh: 'https://dns10.quad9.net/dns-query', docs: 'https://docs.quad9.net/services/' },
  { id: 'adguard', name: 'AdGuard DNS', detail: 'Additional ad and tracker blocking upstream', ips: ['94.140.14.14', '94.140.15.15'], ipv6: ['2a10:50c0::ad1:ff', '2a10:50c0::ad2:ff'], tls: 'dns.adguard-dns.com', doh: 'https://dns.adguard-dns.com/dns-query', docs: 'https://adguard-dns.io/en/public-dns.html' },
  { id: 'adguard-unfiltered', name: 'AdGuard DNS Unfiltered', detail: 'No additional provider filtering', ips: ['94.140.14.140', '94.140.14.141'], ipv6: ['2a10:50c0::1:ff', '2a10:50c0::2:ff'], tls: 'unfiltered.adguard-dns.com', doh: 'https://unfiltered.adguard-dns.com/dns-query', docs: 'https://adguard-dns.io/en/public-dns.html' },
]
type Provider = typeof providers[number]
type Protocol = 'udp' | 'tcp' | 'tls' | 'https'
function preset(p:Provider,protocol:Protocol,managed:boolean,ipv6=false):string[]{
  const ips=ipv6?p.ipv6:p.ips
  if(managed)return protocol==='tls'?ips.map(ip=>ip+'@853#'+p.tls):ips
  if(protocol==='https')return ipv6?[]:[p.doh]
  if(protocol==='tls')return ipv6?[]:['tls://'+p.tls]
  return protocol==='tcp'?ips.map(ip=>'tcp://'+(ip.includes(':')?'['+ip+']':ip)):ips
}
function ProviderList({managed,disabled,protocol,items,onChange}:{
  managed:boolean;disabled?:boolean;protocol:Protocol;items:string[];onChange:(items:string[],p:Provider,adding:boolean)=>void
}){
  const toggle=(p:Provider,entries:string[],on:boolean)=>{
    const next=toggleAddresses(items,entries,on)
    onChange(next,p,on)
  }
  return <div class="overflow-x-auto mb-4"><table class="tbl"><thead><tr><th>Provider</th><th>IPv4 / endpoint</th>{(managed||protocol==='udp'||protocol==='tcp')&&<th>IPv6</th>}</tr></thead><tbody>
    {providers.map(p=>{
      const base=preset(p,protocol,managed),v6=preset(p,protocol,managed,true)
      const check=(entries:string[],label:string)=><Check label={label} hint={entries.join(', ')} checked={entries.length>0&&entries.every(x=>items.includes(x))} disabled={disabled||entries.length===0} onChange={on=>toggle(p,entries,on)}/>
      return <tr key={p.id}><td><a href={p.docs} target="_blank" rel="noopener noreferrer" class="font-semibold">{p.name}</a><div class="hint">{p.detail}</div></td><td>{check(base,'Use '+p.name)}</td>{(managed||protocol==='udp'||protocol==='tcp')&&<td>{check(v6,'Include IPv6')}</td>}</tr>
    })}
  </tbody></table><p class="hint mt-2">Choose one or several providers. Provider-level filtering cannot be overridden by local allowlists. IPv6 requires working connectivity.</p></div>
}
function ServerList({items,disabled,onChange,label,hint}:{
  items:string[];disabled?:boolean;onChange:(items:string[])=>void;label:string;hint:string
}){
  const [custom,setCustom]=useState('')
  const move=(i:number,delta:number)=>onChange(moveAddress(items,i,delta))
  const add=()=>{if(custom.trim()){onChange(appendCustom(items,custom));setCustom('')}}
  return <div class="mb-4"><h3 class="font-semibold mb-1">{label}</h3><p class="hint mb-2">{hint}</p>
    {items.length?<div class="overflow-x-auto"><table class="tbl"><thead><tr><th>Server address</th><th class="num">Order / remove</th></tr></thead><tbody>{items.map((x,i)=><tr key={i}><td><input class="input font-mono min-w-40" aria-label={'Server address '+(i+1)} value={x} disabled={disabled} spellcheck={false} onInput={e=>onChange(items.map((y,k)=>k===i?e.currentTarget.value:y))}/></td><td class="num whitespace-nowrap"><Button kind="quiet" small aria-label={'Move '+x+' up'} disabled={disabled||i===0} onClick={()=>move(i,-1)}><Icon n="up"/></Button><Button kind="quiet" small aria-label={'Move '+x+' down'} disabled={disabled||i===items.length-1} onClick={()=>move(i,1)}><Icon n="down"/></Button><Button kind="quiet" small aria-label={'Remove '+x} disabled={disabled} onClick={()=>onChange(items.filter((_,k)=>k!==i))}><Icon n="trash"/></Button></td></tr>)}</tbody></table></div>:<Empty>No forwarding servers selected.</Empty>}
    <div class="mt-3"><Area label="Add custom servers" rows={3} value={custom} onChange={setCustom} disabled={disabled} hint="Enter one server per line. Existing selections are retained."/><Button small disabled={disabled||!custom.trim()} onClick={add}>Add to list</Button></div>
  </div>
}
function DirectProviders({v,S,op}:Any){
  const [protocol,setProtocol]=useState<Protocol>('tls')
  return <><Select label="Transport for provider presets" value={protocol} onChange={x=>setProtocol(x as Protocol)} disabled={!op} options={[['tls','DNS over TLS'],['https','DNS over HTTPS'],['udp','Standard DNS (UDP)'],['tcp','Standard DNS (TCP)']]}/>
    <ProviderList managed={false} disabled={!op} protocol={protocol} items={v.upstream_dns} onChange={(entries,p,adding)=>S({upstream_dns:entries,...(adding&&(protocol==='tls'||protocol==='https')&&!v.bootstrap_dns.some((x:string)=>x.trim())?{bootstrap_dns:[...p.ips]}:{})})}/>
  </>
}

function Benchmark({ nodes }: { nodes: Any[] }) {
  const [node, setNode] = useState('')
  const [rows, setRows] = useState<Any[]>([])
  const [progress, setProgress] = useState(0)
  const act = useAction()
  const controller = useRef<AbortController | null>(null)
  useEffect(() => () => controller.current?.abort(), [])
  const targets = [{ id: 'adguard', name: 'AdGuard Home (current path)' }, { id: 'resolver', name: 'Local Unbound' }, ...providers.map(p => ({ id: 'probe-' + p.id, name: p.name + ' · ' + p.ips[0] }))]
  const compare = async () => {
    const abort = new AbortController()
    controller.current = abort
    setRows([]); setProgress(0)
    const names = ['example.com', 'iana.org', 'wikipedia.org', 'example.com', 'iana.org', 'wikipedia.org']
    const collected: Any[] = []
    try {
      for (let i = 0; i < names.length && !abort.signal.aborted; i++) {
        const results = await Promise.all(targets.map(async t => {
          const result = await api<Any[]>('POST', '/diagnostics/lookup', { node, name: names[i], type: 'A', net: 'udp', target: t.id, dnssec: false }, {}, abort.signal)
          return result.map(r => ({ ...r, target: t.id, label: t.name, domain: names[i], round: i + 1 }))
        }))
        if (abort.signal.aborted) break
        collected.push(...results.flat())
        setRows([...collected]); setProgress(i + 1)
      }
    } catch (e) {
      if (!abort.signal.aborted) throw e
    } finally { controller.current = null }
  }
  const groups = new Map<string, Any[]>()
  for (const row of rows) { const k = row.node + ':' + row.target; const a = groups.get(k) ?? []; a.push(row); groups.set(k, a) }
  return <Section title="Resolver comparison" about="Measure DNS response times from the DNS servers themselves, not from your browser."><p class="hint mb-3">Six queries per target: three public names, then the same names again. Local and public caches may already contain them. External tests use ordinary DNS on the listed IPv4 addresses and disclose only those test names. No settings are changed; this is not a benchmark of encrypted transport.</p>
    <div class="flex flex-wrap items-end gap-3"><Select label="Test from" value={node} onChange={setNode} disabled={act.busy} options={[['', 'Every node'], ...nodes.map(n => [n.id, n.name] as [string, string])]} />
      <Button kind="primary" busy={act.busy} disabled={!can('operator')} onClick={() => void act.run(compare)}>Compare resolvers</Button>{act.busy && <Button onClick={() => controller.current?.abort()}>Stop</Button>}</div>
    <Problem text={act.error} />{(progress > 0 || act.busy) && <p role="status" class="hint mt-2">{progress} of 6 rounds complete</p>}
    {groups.size > 0 && <div class="overflow-x-auto mt-3"><table class="tbl"><thead><tr><th>Node</th><th>Resolver</th><th class="num">Answers</th><th class="num">Errors / empty</th><th class="num">Median</th><th class="num">Slowest</th></tr></thead><tbody>{[...groups].map(([k, a]) => {
      const valid = a.filter(r => r.ok && r.data?.ok && r.data?.answers?.length && Number.isFinite(r.data?.us))
      const times = valid.map(r => Number(r.data.us)).sort((a, b) => a - b), mid = Math.floor(times.length / 2)
      const median = times.length % 2 ? times[mid] : (times[mid - 1] + times[mid]) / 2
      return <tr key={k}><td>{a[0].name}</td><td>{a[0].label}</td><td class="num">{valid.length}/{a.length}</td><td class="num">{a.length - valid.length}</td><td class="num">{times.length ? ms(median) : '—'}</td><td class="num">{times.length ? ms(times[times.length - 1]) : '—'}</td></tr>
    })}</tbody></table></div>}
  </Section>
}

function ResolverHistory({ nodes }: { nodes: Any[] }) {
  const [selected, setSelected] = useState('')
  const [hours, setHours] = useState('24')
  const node = selected || nodes[0]?.id || ''
  const q = useApi<Any>(node ? '/nodes/' + encodeURIComponent(node) + '/resolver-history?hours=' + hours : null, [], 60000)
  const median = (values: number[]) => {
    const a = [...values].sort((x,y) => x-y), n = a.length
    return n === 0 ? null : n%2 ? a[Math.floor(n/2)] : (a[n/2-1]+a[n/2])/2
  }
  return <Section title="Resolver performance history" about="Every five minutes, each node measures three public names through its configured DNS paths. Results survive restarts for up to seven days.">
    <div class="grid sm:grid-cols-2 gap-4 mb-4"><Select label="DNS node" value={node} onChange={setSelected} options={nodes.map(n => [n.id,n.name] as [string,string])} /><Select label="Time range" value={hours} onChange={setHours} options={ [['24','Last 24 hours'],['168','Last 7 days']] } /></div>
    <p class="hint mb-3">Synthetic samples can hit caches and may be affected by filtering. They do not measure a public provider independently. Changing upstream policy starts a different comparison series.</p>
    {!node ? <Empty>No nodes are available.</Empty> : <Data q={q} skeleton="form">{d => {
      const samples: Any[] = d.samples ?? []
      const paths = [...new Set<string>(samples.map(s => s.path))]
      const history = [...samples].reverse()
      const observed: Any[] = d.upstreams ?? []
      const upstreams = [...new Set<string>(observed.map(s => s.upstream))]
      return <>
        {!samples.length ? <Empty>No samples yet. The first checks run when the service starts.</Empty> : <div class="overflow-x-auto"><table class="tbl"><thead><tr><th>Configured path</th><th class="num">Latest successful median</th><th class="num">Earlier median (same policy)</th><th class="num">Change</th><th class="num">Failed queries</th></tr></thead><tbody>{paths.map(path => {
          const rows = history.filter(s => s.path === path)
          const current = rows[0]
          const good = rows.filter(s => s.policy === current.policy && s.answers > 0)
          const latest = good[0], earlier = median(good.slice(1).map(s => s.medianUs))
          const delta = latest && earlier !== null && earlier > 0 ? 100*(latest.medianUs-earlier)/earlier : null
          return <tr key={path}><td>{path === 'adguard' ? 'AdGuard Home' : 'Managed Unbound'}<div class="hint">{new Date(current.ts).toLocaleString()}</div></td><td class="num">{latest ? ms(latest.medianUs) : 'No answer'}</td><td class="num">{earlier === null ? 'Not enough data' : ms(earlier)}</td><td class="num">{delta === null ? '—' : <State t={delta > 25 ? 'warn' : 'off'}>{delta > 0 ? '+' : ''}{delta.toFixed(0)}%</State>}</td><td class="num">{rows.reduce((n,s) => n+s.failures,0)}/{rows.length*3}</td></tr>
        })}</tbody></table>
        <details class="mt-3"><summary>Recent sample history</summary><table class="tbl"><thead><tr><th>Time</th><th>Path</th><th>Policy</th><th class="num">Median</th><th class="num">Slowest</th><th class="num">Answers</th></tr></thead><tbody>{history.slice(0,96).map(s => <tr key={s.ts+':'+s.path}><td>{new Date(s.ts).toLocaleString()}</td><td>{s.path}</td><td class="mono">{s.policy}</td><td class="num">{s.answers ? ms(s.medianUs) : '—'}</td><td class="num">{s.answers ? ms(s.maxUs) : '—'}</td><td class="num">{s.answers}/3</td></tr>)}</tbody></table></details></div>}
        <h3 class="font-semibold mt-5 mb-2">Actual upstream response history</h3>
        <p class="hint mb-2">Hourly uncached client-query timings from retained AdGuard logs. These include processing overhead. With Unbound, the recorded upstream is the local Unbound service, not its individual public forwarders. An NXDOMAIN is a valid DNS answer.</p>
        {!d.queryCollection && <Notice t="warn" title="Query collection is disabled">Only already retained query records are available here.</Notice>}
        {upstreams.length > 0 && <div class="overflow-x-auto mb-4"><table class="tbl"><thead><tr><th>Upstream</th><th class="num">Most recent hour average</th><th class="num">Earlier weighted average</th><th class="num">Change</th><th class="num">Queries this hour</th></tr></thead><tbody>{upstreams.map(upstream => {
          const rows = observed.filter(s => s.upstream === upstream)
          const latest = rows[0], previous = rows.slice(1), count = previous.reduce((n,s) => n+s.count,0)
          const baseline = count ? previous.reduce((n,s) => n+s.averageUs*s.count,0)/count : null
          const delta = baseline !== null && baseline > 0 ? 100*(latest.averageUs-baseline)/baseline : null
          return <tr key={upstream}><td class="mono">{upstream}</td><td class="num">{ms(latest.averageUs)}</td><td class="num">{baseline === null ? 'Not enough data' : ms(baseline)}</td><td class="num">{delta === null ? '—' : <State t={delta > 25 ? 'warn' : 'off'}>{delta > 0 ? '+' : ''}{delta.toFixed(0)}%</State>}</td><td class="num">{num(latest.count)}</td></tr>
        })}</tbody></table></div>}
        {(d.upstreams ?? []).length ? <div class="overflow-x-auto"><table class="tbl"><thead><tr><th>Hour</th><th>Upstream</th><th class="num">Queries</th><th class="num">Average</th><th class="num">Slowest</th><th class="num">Other response codes</th></tr></thead><tbody>{d.upstreams.slice(0,168).map((s: Any) => <tr key={s.ts+':'+s.upstream}><td>{new Date(s.ts).toLocaleString()}</td><td class="mono">{s.upstream}</td><td class="num">{num(s.count)}</td><td class="num">{ms(s.averageUs)}</td><td class="num">{ms(s.maxUs)}</td><td class="num">{num(s.errors)}</td></tr>)}</tbody></table></div> : <Empty>No retained uncached upstream requests in this range.</Empty>}
      </>
    }}</Data>}
  </Section>
}

export function Resolvers() {
  const allNodes = useApi<Any[]>('/nodes', ['status'], 15000)
  const nodes={...allNodes,data:allNodes.data?.filter(n=>(n.policyId||'default')===policyID())??null}
  const act = useAction()
  const tabs:[string,string][]=[['state','Overview'],['providers','DNS providers'],['recursion','Recursion & cache'],['zones','Private zones'],['upstreams','AdGuard upstreams'],['benchmark','Compare resolvers'],['history','Performance history']]
  const requested=useLocation().query.get('tab')||'state'
  const tab=tabs.some(([k])=>k===requested)?requested:'state'
  // Keep both drafts mounted at page scope while switching tabs.
  const policy=useSection('resolver'), upstreams=useSection('upstreams')
  const [name, setName] = useState('')
  const flush = (n: Any) => act.run(() => api('POST', `/nodes/${n.id}/flush`, { name }), `Cache cleared on ${n.name}`)
  return <Page title="Resolvers" about="Choose direct recursion, a public DNS provider, or your own upstream servers. Filtering and floating addresses remain on the cluster.">
    <Tabs tabs={tabs} value={tab} onChange={t=>go('/resolvers?tab='+t,true)}/>
    {(policy.dirty||upstreams.dirty)&&<p class="hint mb-3">Unsaved changes: {[policy.dirty?'Managed resolver':null,upstreams.dirty?'AdGuard upstreams':null].filter(Boolean).join(', ')}. Switch tabs without losing this draft.</p>}
    <Problem text={act.error} />
    {tab==='state'&&<Section title="State" flush actions={can('operator') && <input class="input !w-60" aria-label="Domain to clear from caches" placeholder="Domain to clear, or empty for all" value={name} onInput={e => setName(e.currentTarget.value)} />}><Data q={nodes}>{l => <table class="tbl"><thead><tr><th>Node</th><th>Resolver</th><th class="num">Lookups</th><th class="num">From cache</th><th class="num">Average recursion</th><th class="num">Failed validation</th><th>Running</th><th></th></tr></thead><tbody>{l.map(n => { const r = n.live?.resolver, s = r?.stats; return <tr key={n.id}><td class="font-semibold">{n.name}</td>
      {!n.online || !r ? <td colSpan={6}><State t="bad">Offline, no current data</State></td> : !r.managed ? <td colSpan={6} class="text-dim">Not managed. This node uses other upstream servers.</td> : <><td><State t={r.ok ? 'ok' : 'bad'}>{r.ok ? 'Unbound ' + s.version : r.error}</State><div class="hint mono">{r.addr}</div></td><td class="num">{num(s.queries)}</td><td class="num">{pct(s.cacheHits, s.queries)}</td><td class="num">{s.recursionSeconds ? ms(s.recursionSeconds * 1e6) : 'none yet'}</td><td class="num">{num(s.bogus)}</td><td>{span(s.uptime)}</td></>}
      <td class="num">{can('operator') && <Button small disabled={!n.online || !r?.managed || act.busy} onClick={() => void flush(n)}>Clear cache</Button>}</td></tr> })}</tbody></table>}</Data></Section>}
    {['providers','recursion','zones'].includes(tab)&&<Policy nodes={nodes.data??[]} s={policy} tab={tab}/>}
    {tab==='upstreams'&&<Upstreams nodes={nodes.data??[]} s={upstreams}/>}
    {tab==='benchmark'&&<Benchmark nodes={nodes.data??[]}/>}
    {tab==='history'&&<ResolverHistory nodes={nodes.data??[]}/>}
  </Page>
}

function Upstreams({ nodes,s }: { nodes: Any[];s:ReturnType<typeof useSection<Any>> }) {
  const local = '127.0.0.1:5335', v = s.value, S = (p: Any) => s.set({ ...v, ...p })
  const none = nodes.filter(n => n.live && !n.live.resolver.managed)
  const op = can('operator')
  return <Data q={s.q}>{() => { if (!v) return null; const defaults = v.upstream_dns.filter((x: string) => !x.trim().startsWith('[/')); const only = defaults.length === 1 && defaults[0] === local; return <Section title="Where AdGuard Home sends lookups"><Overridden s={s} />
    <p class="mb-3"><State t={only ? 'ok' : 'off'}>{only ? 'Default to local Unbound' : 'To the servers below'}</State></p>
    {only && none.length > 0 && <Notice t="bad" title={`${none.map(n => n.name).join(', ')} has no local resolver`}>These nodes cannot resolve names with this setting. Give them their own value in their local settings.</Notice>}
    {!only && op && <div class="mb-4"><Button onClick={() => confirmThen({ title: 'Use local Unbound?', body: 'This replaces the default upstream and bootstrap entries and removes fallback servers. Existing domain-specific upstreams are retained. Review the draft before saving.', action: 'Use local resolver', run: () => S({ upstream_dns: [local, ...v.upstream_dns.filter((x: string) => x.trim().startsWith('[/'))], bootstrap_dns: [local], fallback_dns: [] }) })}>Use local Unbound</Button></div>}
    <details class="mb-4"><summary class="font-semibold">Choose a provider directly in AdGuard Home</summary><p class="hint my-3">Advanced: direct upstreams may bypass Unbound for default requests, including its private zones and local cache; selection depends on the AdGuard Home upstream mode. For installations with managed Unbound, use the DNS providers tab to retain those features.</p>
      <DirectProviders v={v} S={S} op={op}/></details>
    {v.use_private_ptr_resolvers && !v.local_ptr_upstreams.some((x: string) => x.trim()) && <Notice t="warn" title="Private reverse DNS needs an explicit local server">This legacy setting is treated as disabled until you configure a private DNS server. It must not inherit a node's operating-system resolver.</Notice>}
    <div class="grid md:grid-cols-2 gap-4"><ServerList label="Upstream servers" hint="Order and edit the list; domain rules may use [/home.arpa/]192.168.0.1. AdGuard selects servers according to its mode." items={v.upstream_dns} disabled={!op} onChange={upstream_dns=>S({upstream_dns})}/><Area label="Fallback servers" rows={4} hint="Used only when every upstream fails. Empty by default, so lookups never go to a public service unasked." value={v.fallback_dns.join('\n')} onChange={x => S({ fallback_dns: x.split('\n') })} />
      <Area label="Bootstrap servers" rows={2} hint="Find the addresses of encrypted upstream servers. If this list is empty, AdGuard Home uses public ones, so it must have an entry." value={v.bootstrap_dns.join('\n')} onChange={x => S({ bootstrap_dns: x.split('\n') })} /><Area label="Servers for private addresses" rows={2} hint="Enter a DNS server authoritative for your private reverse zones. Never use the cluster’s own floating address or a public resolver here." value={v.local_ptr_upstreams.join('\n')} onChange={x => S({ local_ptr_upstreams: x.split('\n'), ...(x.trim() ? {} : { use_private_ptr_resolvers: false }) })} />
      <div class="md:col-span-2"><p class="hint mb-2">Parallel mode races multiple configured AdGuard upstreams for the first usable answer. It increases upstream traffic and does not combine DNS records. Use providers with compatible filtering policies.</p><Button disabled={!op || v.upstream_mode === 'parallel'} onClick={() => S({ upstream_mode: 'parallel' })}>Prefer fastest response (parallel)</Button></div><Select label="With several upstream servers" value={v.upstream_mode} onChange={upstream_mode => S({ upstream_mode })} options={[['load_balance', 'Adaptive: favor reliable, fast servers'], ['parallel', 'Parallel: first response wins'], ['fastest_addr', 'Fastest returned IP (extra connection tests)']]} /><NumberInput label="Wait for an answer (seconds)" min={1} value={v.upstream_timeout} onChange={upstream_timeout => S({ upstream_timeout })} />
      <Check label="Look up names of private addresses" hint="Requires explicit private DNS servers; defaults to off when none are configured." disabled={!op || (!v.use_private_ptr_resolvers && !v.local_ptr_upstreams.some((x: string) => x.trim()))} checked={v.use_private_ptr_resolvers} onChange={use_private_ptr_resolvers => S({ use_private_ptr_resolvers })} /><Check label="Show device names for clients" checked={v.resolve_clients} onChange={resolve_clients => S({ resolve_clients })} /></div><SaveBar s={s} /></Section> }}</Data>
}

function Policy({ nodes,s,tab }: { nodes: Any[];s:ReturnType<typeof useSection<Any>>;tab:string }) {
  const v = s.value, S = (p: Any) => s.set({ ...v, ...p }), op = can('operator')
  return <Data q={s.q}>{() => v && <>{tab==='providers'&&<Section title="DNS providers" about="Recommended for managed nodes: retain Unbound caching, local zones and DNSSEC."><Overridden s={s} />
      <p class="mb-3"><State t="off">{v.forwardAll ? 'Forwarding to selected servers' : 'Independent recursive DNS'}</State></p>
      {nodes.some(n => n.live && !n.live.resolver.managed) && <Notice t="warn" title="Some nodes do not run managed Unbound">Configure those nodes through AdGuard Home upstream settings or node overrides. This section affects only managed Unbound instances.</Notice>}
      <div class="grid gap-4 mb-4"><Check label="Forward public DNS lookups to selected servers" hint="Off keeps direct recursion. Private forwarding zones and local records remain in effect." checked={v.forwardAll} disabled={!op} onChange={forwardAll=>S({forwardAll})}/>
      <Check label="Encrypt forwarding with DNS over TLS" checked={v.forwardTls} disabled={!op} onChange={tls=>{
        // Convert known provider entries only. Custom entries remain editable
        // because their certificate names cannot be inferred.
        const previous:Protocol=v.forwardTls?'tls':'udp',next:Protocol=tls?'tls':'udp'
        const known=new Map<string,string>()
        for(const p of providers)for(const ipv6 of [false,true]){
          const old=preset(p,previous,true,ipv6),fresh=preset(p,next,true,ipv6)
          old.forEach((x,i)=>known.set(x,fresh[i]))
        }
        S({forwardTls:tls,forwardServers:[...new Set(v.forwardServers.map((x:string)=>known.get(x)||x))]})
      }}/></div>
      <ProviderList managed={true} disabled={!op} protocol={v.forwardTls?'tls':'udp'} items={v.forwardServers} onChange={(forwardServers,_p,adding)=>S({forwardServers,...(adding?{forwardAll:true}:{})})}/>
      <ServerList label="Selected forwarding servers" hint={v.forwardTls?'One IP@port#certificate-name per entry (for example 192.0.2.1@853#dns.example.net). All forwarders share TLS mode. Unbound selects based on observed performance, not strict list order.':'One IP address per entry, optional @port. Unbound selects based on observed performance, not strict list order.'} items={v.forwardServers} disabled={!op} onChange={forwardServers=>S({forwardServers})}/>
      {v.forwardServers.some((x:string)=>v.forwardTls?!x.includes('#'):x.includes('#'))&&<Notice t="warn" title="Review custom server transport">Custom addresses must match the selected transport. For TLS, provide the certificate name and port. For ordinary DNS, remove the TLS certificate name and use the correct DNS port.</Notice>}
      {v.forwardAll&&!v.forwardServers.length&&<Notice t="warn" title="No forwarding servers">Add at least one server or turn off forwarding to use independent recursion.</Notice>}
      <SaveBar s={s}/></Section>}
    {tab==='recursion'&&<Section title="Recursion and validation" about="Applies to the managed resolver on every node. Each node checks a new configuration before using it, and goes back if it does not work."><Overridden s={s} />
    <p class="mb-4 max-w-[46rem] hint">{v.forwardAll ? 'The chosen upstream resolves public names. Unbound keeps its local cache and configured DNSSEC validation.' : 'Direct recursion contacts root, top-level-domain and authoritative servers rather than relying on one public provider. These requests are not encrypted.'}</p>
    <div class="grid sm:grid-cols-2 gap-4"><Check label="Validate DNSSEC signatures" hint="Rejects forged answers for signed domains." checked={v.dnssec} onChange={x => x ? S({ dnssec: true }) : confirmThen({ title: 'Stop validating DNSSEC?', body: 'Forged answers would be accepted on every node. The change takes effect when you save.', action: 'Turn off', danger: true, run: () => S({ dnssec: false }) })} /><Check label="Send each server only the part of the name it needs" hint="QNAME minimization." checked={v.qnameMinimization} onChange={qnameMinimization => S({ qnameMinimization })} />
      <Check label="Protect against rebinding" hint="Removes private addresses from answers of public domains." checked={v.rebindProtection} onChange={x => x ? S({ rebindProtection: true }) : confirmThen({ title: 'Stop rebinding protection?', body: 'Websites could then point their names at devices in your network. If one domain needs this, list it as an exception instead.', action: 'Turn off', danger: true, run: () => S({ rebindProtection: false }) })} /><Check label="Derive missing names from signed answers" hint="Aggressive NSEC. Fewer lookups for names that do not exist." checked={v.aggressiveNsec} onChange={aggressiveNsec => S({ aggressiveNsec })} />
      <Check label="Refresh popular names early" checked={v.prefetch} onChange={prefetch => S({ prefetch })} /><Check label="Use expired answers when servers do not respond" checked={v.serveExpired} onChange={serveExpired => S({ serveExpired })} /><Check label="Use IPv6 for recursion" hint="Turn off if this network has no working IPv6." checked={v.ipv6} onChange={ipv6 => S({ ipv6 })} /><NumberInput label="Cache size in MB" hint="0 chooses a size that suits each node's memory." min={0} max={16384} value={v.cacheMb} onChange={cacheMb => S({ cacheMb })} />
      <NumberInput label="Shortest cache time (seconds)" min={0} max={3600} value={v.minTtl} onChange={minTtl => S({ minTtl })} /><NumberInput label="Longest cache time (seconds)" min={0} max={604800} value={v.maxTtl} onChange={maxTtl => S({ maxTtl })} />
      <Area label="Domains that may use private addresses" rows={3} hint="Exceptions to rebinding protection. One per line." value={v.privateDomains.join('\n')} onChange={x => S({ privateDomains: x.split('\n') })} /></div>
    <SaveBar s={{ ...s, save: (x: Any, m?: string) => s.save({ ...x, privateDomains: x.privateDomains.filter((d: string) => d.trim()) }, m) }} /></Section>}
    {tab==='zones'&&<Section title="Private zones" about="Send lookups for a domain to a server in your network, such as a router or domain controller." actions={op && <Button onClick={() => S({ forwardZones: [...v.forwardZones, { zone: '', servers: [''], dnssec: false }] })}>Add zone</Button>}>
      {v.forwardZones.length ? <div class="grid gap-3">{v.forwardZones.map((z: Any, i: number) => { const set = (p: Any) => S({ forwardZones: v.forwardZones.map((y: Any, k: number) => k === i ? { ...y, ...p } : y) }); return <div key={i} class="grid sm:grid-cols-[1fr_1fr_auto_auto] gap-3 items-end"><Input label="Domain" mono value={z.zone} onChange={zone => set({ zone })} placeholder="corp.example" /><Input label="Servers, separated by commas" mono value={z.servers.join(', ')} onChange={x => set({ servers: x.split(',').map(y => y.trim()) })} placeholder="192.168.0.1" /><div class="pb-2"><Check label="DNSSEC" checked={z.dnssec} onChange={dnssec => set({ dnssec })} /></div><Button kind="quiet" aria-label="Delete zone" onClick={() => S({ forwardZones: v.forwardZones.filter((_: Any, k: number) => k !== i) })}><Icon n="trash" /></Button></div> })}</div> : <Empty>None. All domains are resolved directly.</Empty>}<SaveBar s={s} /></Section>}
    </>}</Data>
}

