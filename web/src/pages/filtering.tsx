import { useState } from 'preact/hooks'
import { Any, api, bytes, can, go, lines, num, plural, useApi, useLocation, when } from '../lib'
import { Area, Button, Check, confirmThen, Data, Dialog, Empty, Facts, Icon, Input, Json, Notice, NumberInput, Page, Problem, Section, Select, State, Tabs, toast, useAction } from '../ui'
import { Overridden, SaveBar, useSection } from './config'

export function Filtering() {
  const tab = useLocation().query.get('tab') ?? 'blocklists'
  const act = useAction()
  return <Page title="Filtering" about="What the cluster blocks and allows. Changes apply to every node in this policy." actions={can('operator') && <Button busy={act.busy} onClick={() => void act.run(async () => { const r = await api<Any[]>('POST', '/filters/refresh', {}); const bad = r.filter(x => !x.ok); toast(bad.length ? 'Not refreshed on ' + bad.map(b => b.name).join(', ') : 'Lists are up to date on every node in this policy', bad.length ? 'warn' : 'ok') })}>Update lists now</Button>}>
    <Tabs value={tab} onChange={t => go('/filtering?tab=' + t, true)} tabs={[['blocklists', 'Blocklists'], ['allowlists', 'Allowlists'], ['rules', 'Custom rules'], ['services', 'Blocked services'], ['safety', 'Safe browsing'], ['policy', 'DNS policy'], ['test', 'Test a domain']]} />
    <Problem text={act.error} />
    {(tab === 'blocklists' || tab === 'allowlists') && <Lists key={tab} kind={tab} />}
    {tab === 'rules' && <Rules />}{tab === 'services' && <Services />}{tab === 'safety' && <Safety />}{tab === 'policy' && <Policy />}{tab === 'test' && <Test />}
  </Page>
}

const impact: Record<string, [Any, string]> = { low: ['off', 'Lower risk'], medium: ['warn', 'Moderate risk'], high: ['bad', 'High risk'], unknown: ['warn', 'Unclassified'] }
const cat: Record<string, string> = { ads: 'Ads and tracking', malware: 'Malware', phishing: 'Phishing and scams', iot: 'Device telemetry', bypass: 'DNS bypass', abuse: 'Often abused', service: 'Service blocking', content: 'Content restrictions', allow: 'Filtering exceptions' }

function Lists({ kind }: { kind: string }) {
  const s = useSection<Any[]>(kind)
  const f = useApi<Any>('/filters', ['sync'], 60000)
  const [e, setE] = useState<Any>(null)
  const [presets, setPresets] = useState(false)
  const op = can('operator'), white = kind === 'allowlists'
  const info = (url: string) => (f.data?.nodes ?? []).map((n: Any) => ({ name: n.name, ok: n.ok, x: (white ? n.data?.whitelist_filters : n.data?.filters)?.find((y: Any) => y.url === url) }))
  const save = (l: Any[], m: string, d?: string) => s.save(l, m, d)
  return <Data q={s.q}>{() => s.value && <>
    <Overridden s={s} />{!e && !presets && <Problem text={s.error} />}
    <Section title={white ? 'Allowlists' : 'Blocklists'} flush about={white ? 'Domains on these lists are never blocked.' : 'Each node downloads the lists itself, so blocking continues if another node is down.'} actions={op && <>{!white && <Button onClick={() => setPresets(true)}>Browse all blocklists</Button>}<Button kind="primary" onClick={() => setE({ name: '', url: '' })}>Add list</Button></>}>
      {s.value.length ? <table class="tbl"><thead><tr><th>List</th><th class="num">Rules</th><th>Last updated</th><th>State</th><th></th></tr></thead><tbody>{s.value.map((l, i) => {
        const n = info(l.url), have = n.filter((x: Any) => x.x), bad = l.enabled ? n.filter((x: Any) => x.ok && (!x.x || !x.x.rules_count)) : []
        const old = have.map((x: Any) => x.x.last_updated).filter(Boolean).sort()[0]
        return <tr key={l.url}><td><b class="font-semibold">{l.name}</b><div class="hint mono">{l.url}</div></td><td class="num">{have.length ? num(Math.max(...have.map((x: Any) => x.x.rules_count))) : 'unknown'}</td><td>{old ? when(old) : l.enabled ? 'not yet' : ''}</td>
          <td>{!l.enabled ? <State t="off">Off</State> : bad.length ? <State t="warn">Not loaded on {bad.map((x: Any) => x.name).join(', ')}</State> : <State t="ok">On</State>}</td>
          <td class="num whitespace-nowrap">{op && <><Button small disabled={s.busy} onClick={() => { const run = async () => { if (!await save(s.value!.map((x, k) => k === i ? { ...x, enabled: !x.enabled } : x), `${l.enabled ? 'Switched off' : 'Switched on'} ${l.name}`)) throw new Error('Reload the page and try again.') }; if (l.enabled || white) void run().catch(e => toast(e.message, 'bad')); else confirmThen({ title: 'Enable ' + l.name + '?', body: 'This activates the entire list across every node in this policy. It may block critical services; review its purpose in the catalog before enabling.', action: 'Enable across cluster', danger: true, run }) }}>{l.enabled ? 'Turn off' : 'Turn on'}</Button> <Button small kind="quiet" aria-label={'Delete ' + l.name} onClick={() => confirmThen({ title: `Delete ${l.name}?`, body: 'Every node stops using this list.', action: 'Delete', danger: true, run: async () => { if (!await save(s.value!.filter((_, k) => k !== i), `Deleted list ${l.name}`, 'Deleted')) throw new Error('Reload the page and try again.') } })}><Icon n="trash" /></Button></>}</td></tr>
      })}</tbody></table> : <Empty>{white ? 'No allowlists. Single exceptions are easier to keep as custom rules.' : 'Nothing is blocked by a list yet. Start with one general list from the catalog.'}</Empty>}
    </Section>
    {!white && <Engine />}
    {e && <AddList e={e} setE={setE} s={s} kind={kind} />}
    {presets && <Presets s={s} onClose={() => setPresets(false)} />}
  </>}</Data>
}

function AddList({ e, setE, s, kind }: Any) {
  const [r, setR] = useState<Any>(null)
  const [review, setReview] = useState(false)
  const act = useAction()
  const white = kind === 'allowlists'
  const add = async () => {
    if (await s.save([...s.value, { name: e.name || r.title || e.url, url: e.url.trim(), enabled: true }], `Added list ${e.name || r.title || e.url}`)) setE(null)
  }
  return <Dialog title={review ? 'Confirm custom blocklist' : white ? 'Add allowlist' : 'Add blocklist'} onClose={() => !s.busy && setE(null)} footer={<>
    <Button disabled={s.busy} onClick={() => review ? setReview(false) : setE(null)}>{review ? 'Back' : 'Cancel'}</Button>
    {review ? <Button kind="danger" busy={s.busy} onClick={add}>Confirm and enable policy-wide</Button> : r && !r.duplicateOf ? <Button kind="primary" busy={s.busy} onClick={() => white ? void add() : setReview(true)}>Add for all nodes in this policy</Button> : <Button kind="primary" busy={act.busy} disabled={!e.url} onClick={() => void act.run(async () => setR(await api('POST', '/filters/validate', { url: e.url.trim() })))}>Check list</Button>}
  </>}>
    {review ? <Notice t={r.broadRules ? 'bad' : 'warn'} title={r.broadRules ? 'Potentially disruptive rules detected' : 'Unclassified external blocklist'}>This list will apply to every node in this policy. {r.broadRules ? 'It contains broad blocking rules that may prevent critical DNS resolution or access to major services.' : 'Its compatibility has not been established. It may block legitimate sites, devices or services.'} Confirm only if you intend to accept this risk.</Notice> : <>
      <Input label="Web address" mono disabled={act.busy} value={e.url} onChange={(url: string) => { setR(null); setE({ ...e, url }) }} placeholder="https://" autofocus />
      <Input label="Name" hint="Leave empty to use the list's own title." value={e.name} onChange={(name: string) => setE({ ...e, name })} />
    </>}
    <Problem text={act.error || s.error} />{r && (r.duplicateOf ? <Notice t="warn" title={`You already use this list as “${r.duplicateOf}”`} /> : <Facts cols={1} items={[['Title', r.title || 'none given'], ['Records', num(r.rules)], ['Size', bytes(r.bytes)]]} />)}
  </Dialog>
}

const feedKey = (u: string) => u.toLowerCase().replace(/^https?:\/\//, '').replace(/\/$/, '')
function Presets({ s, onClose }: Any) {
  const q = useApi<Any>('/filters/catalog', [], 5000)
  const [sel, setSel] = useState<string[]>([])
  const [find, setFind] = useState('')
  const [category, setCategory] = useState('')
  const [risk, setRisk] = useState('')
  const [review, setReview] = useState(false)
  const list: Any[] = q.data?.entries ?? []
  const have = new Set<string>(s.value.map((l: Any) => feedKey(l.url)))
  const picked = list.filter(p => sel.includes(p.url) && !p.deprecated && !have.has(feedKey(p.url)))
  const risky = picked.filter(p => p.impact === 'high' || p.impact === 'unknown')
  const categories = [...new Set<string>(list.map(p => p.category))].sort((a,b) => (cat[a] || a).localeCompare(cat[b] || b))
  const rows = list.filter(p => (!category || p.category === category) && (!risk || p.impact === risk) && [p.name, p.description, p.group, cat[p.category] || p.category].join(' ').toLowerCase().includes(find.toLowerCase()))
  const add = async () => {
    if (await s.save([...s.value, ...picked.map(p => ({ name: p.name, url: p.url, enabled: true }))], 'Added ' + plural(picked.length, 'blocklist'))) onClose()
  }
  return <Dialog title={review ? 'Confirm potentially disruptive blocklists' : 'Blocklist catalog'} wide onClose={() => !s.busy && onClose()} footer={<>
    <Button disabled={s.busy} onClick={() => review ? setReview(false) : onClose()}>{review ? 'Back to catalog' : 'Cancel'}</Button>
    <Button kind={review ? 'danger' : 'primary'} busy={s.busy} disabled={!picked.length} onClick={() => !review && risky.length ? setReview(true) : void add()}>{review ? 'Confirm and enable policy-wide' : picked.length ? 'Add ' + plural(picked.length, 'list') : 'Add selected lists'}</Button>
  </>}>
    <Problem text={s.error} />
    {review ? <>
      <Notice t="bad" title="These lists may disrupt access to legitimate services">All selected lists will be enabled on every node in this policy. DNS, login, VPNs, streaming or device features may be affected. Make sure you can access this manager and restore filtering if necessary.</Notice>
      {risky.map(p => <div key={p.id} class="border-b border-line pb-3"><b>{p.name}</b><p class="hint">{p.reason}</p></div>)}
      <p>{plural(picked.length, 'list')} will be activated across the cluster.</p>
    </> : <Data q={q} skeleton="table">{d => <>
      <p>Browse the complete AdGuard DNS filter registry. Start with a general list; overlapping subscriptions consume extra memory without necessarily improving coverage.</p>
      {d.error && <Notice t="warn" title="Registry refresh unavailable">{d.error}</Notice>}
      <div class="grid gap-3 sm:grid-cols-3">
        <Input label="Search lists" value={find} onChange={setFind} placeholder="Name or purpose" />
        <Select label="Category" options={ [['', 'All categories'], ...categories.map((x): [string,string] => [x, cat[x] || x])] } value={category} onChange={setCategory} />
        <Select label="Impact" options={ [['', 'All risk levels'], ...Object.keys(impact).map((x): [string,string] => [x, impact[x][1]])] } value={risk} onChange={setRisk} />
      </div>
      <div class="flex flex-wrap justify-between gap-2 hint"><span>{num(rows.length)} of {num(list.length)} lists · {num(picked.length)} selected</span><span>{d.source} · {num(list.filter(p => p.rules != null).length)} measured{d.loading ? ' · Measuring records…' : ''}</span></div>
      <p class="hint">Records count non-comment filter lines, not unique blocked domains. Impact is an estimate, not a guarantee. File size is not runtime memory usage.</p>
      {risky.length > 0 && <Notice t="warn" title={plural(risky.length, 'high-risk or unclassified list') + ' selected'}>Review and confirm these selections before they are enabled.</Notice>}
      <div class="overflow-x-auto"><table class="tbl"><thead><tr><th>List and purpose</th><th>Category</th><th class="num">Records / size</th><th>Impact</th></tr></thead><tbody>
        {rows.map(p => <tr key={p.id}>
          <td class="min-w-64"><Check label={p.name} disabled={p.deprecated || have.has(feedKey(p.url))} checked={have.has(feedKey(p.url)) || sel.includes(p.url)} hint={<>{p.description}{' '}{p.homepage && <a href={p.homepage} target="_blank" rel="noreferrer">Project page</a>}{p.deprecated && ' Deprecated.'}{have.has(feedKey(p.url)) && ' Already installed.'}</>} onChange={v => setSel(v ? [...sel, p.url] : sel.filter(x => x !== p.url))} /><div class="hint mt-1">Version {p.version || 'unknown'}{p.updated && ' · ' + p.updated.slice(0,10)}</div></td>
          <td>{cat[p.category] || p.category}{p.group !== p.category && <div class="hint">{p.group}</div>}</td>
          <td class="num whitespace-nowrap">{p.rules != null ? <>{num(p.rules)}<div class="hint">{bytes(p.bytes)}</div><div class="hint">{p.measured?.slice(0,10)}</div></> : p.deprecated ? 'Deprecated' : p.countError || (d.loading ? 'Measuring…' : 'Unavailable')}</td>
          <td class="min-w-48"><State t={impact[p.impact]?.[0] || 'warn'}>{impact[p.impact]?.[1] || 'Unclassified'}</State><div class="hint mt-1">{p.reason}</div></td>
        </tr>)}
      </tbody></table>{!rows.length && <Empty>No lists match your filters.</Empty>}</div>
    </>}</Data>}
  </Dialog>
}

function Engine() {
  const s = useSection('filtering'), p = useSection('protection')
  const hours: [string, string][] = [['0', 'Never'], ['1', 'Every hour'], ['12', 'Every 12 hours'], ['24', 'Every day'], ['72', 'Every 3 days'], ['168', 'Every week']]
  return <Section title="Filtering engine"><Data q={s.q}>{() => s.value && p.value && <>
    <div class="grid sm:grid-cols-2 gap-4"><Check label="Protection" hint="The main switch. When off, nothing is blocked on any node in this policy." checked={p.value.enabled} disabled={!can('operator') || p.busy} onChange={v => v ? void p.save({ enabled: true }, 'Protection switched on') : confirmThen({ title: 'Switch protection off on all nodes in this policy?', body: 'Ads, malware and blocked services become reachable until you switch it on again.', action: 'Switch off', danger: true, run: async () => { await p.save({ enabled: false }, 'Protection switched off') } })} />
      <Check label="Use lists and custom rules" checked={s.value.enabled} onChange={enabled => s.set({ ...s.value, enabled })} />
      <Select label="Update lists" value={String(s.value.interval)} onChange={v => s.set({ ...s.value, interval: Number(v) })} options={hours.some(h => h[0] === String(s.value.interval)) ? hours : [...hours, [String(s.value.interval), `Every ${s.value.interval} hours`]]} /></div><SaveBar s={s} /></>}</Data></Section>
}

function Rules() {
  const s = useSection<string[]>('rules')
  return <Data q={s.q}>{() => s.value && <Section title="Custom rules" about="One rule per line. They take priority over every list."><Overridden s={s} />
    <div class="grid lg:grid-cols-[minmax(0,1fr)_18rem] gap-5"><Area label="Rules" rows={18} value={s.value.join('\n')} onChange={v => s.set(v.split('\n'))} />
      <div class="hint grid gap-2 content-start"><p><span class="mono text-ink">||ads.example.com^</span><br />block a domain and everything below it</p><p><span class="mono text-ink">@@||example.com^</span><br />always allow it</p><p><span class="mono text-ink">||example.com^$client=Tablet</span><br />block it for one client</p><p><span class="mono text-ink">||example.com^$dnstype=AAAA</span><br />block one record type</p><p><span class="mono text-ink">! note</span><br />a comment</p></div></div><SaveBar s={s} /></Section>}</Data>
}

export function Classify({ domain, policy, onDone }: { domain: string; policy: string; onDone: () => void }) {
  const s = useSection<string[]>('rules', policy)
  if (!domain || !s.value) return null
  const add = async (r: string, m: string) => { if (s.value!.includes(r)) { toast('That rule already exists', 'off'); return } if (await s.save([...s.value!.filter(x => x !== (r.startsWith('@@') ? r.slice(2) : '@@' + r)), r], m)) onDone() }
  return <div><p class="hint mb-2">Current DNS policy: {s.q.data?.policyName}</p><div class="flex flex-wrap gap-2"><Button busy={s.busy} disabled={s.stale} onClick={() => void add(`||${domain}^`, `Blocked ${domain}`)}>Block on all nodes in this policy</Button><Button busy={s.busy} disabled={s.stale} onClick={() => void add(`@@||${domain}^`, `Allowed ${domain}`)}>Allow on all nodes in this policy</Button></div>{s.error && <p class="text-err mt-2">{s.error}</p>}</div>
}

const zones = (() => { try { return Intl.supportedValuesOf('timeZone') } catch { return ['UTC'] } })()
const days: [string, string][] = [['mon', 'Monday'], ['tue', 'Tuesday'], ['wed', 'Wednesday'], ['thu', 'Thursday'], ['fri', 'Friday'], ['sat', 'Saturday'], ['sun', 'Sunday']]
const hm = (v: number) => `${String(Math.floor(v / 3600000)).padStart(2, '0')}:${String(Math.floor(v % 3600000 / 60000)).padStart(2, '0')}`
const un = (s: string) => { const [h, m] = s.split(':').map(Number); return (h * 60 + m) * 60000 }

export function ServicePicker({ ids, onChange, disabled }: { ids: string[]; onChange: (v: string[]) => void; disabled?: boolean }) {
  const q = useApi<Any>('/services')
  const [find, setFind] = useState('')
  return <Data q={q}>{d => <><input class="input max-w-xs mb-3" type="search" placeholder="Search services" aria-label="Search services" value={find} onInput={e => setFind(e.currentTarget.value)} />
    <div class="grid grid-cols-[repeat(auto-fill,minmax(11rem,1fr))] gap-x-4 gap-y-1.5 max-h-96 overflow-y-auto p-1">{d.blocked_services.filter((x: Any) => x.name.toLowerCase().includes(find.toLowerCase())).map((x: Any) => <Check key={x.id} label={<span class="font-normal">{x.name}</span>} disabled={disabled} checked={ids.includes(x.id)} onChange={v => onChange(v ? [...ids, x.id] : ids.filter(i => i !== x.id))} />)}</div><p class="hint mt-2">{plural(ids.length, 'service')} selected</p></>}</Data>
}

export function SchedulePicker({ value, onChange, disabled }: { value: Any; onChange: (v: Any) => void; disabled?: boolean }) {
  return <div class="grid gap-3"><div class="max-w-xs"><Select label="Time zone" value={value.time_zone} disabled={disabled} onChange={time_zone => onChange({ ...value, time_zone })} options={[...new Set(['UTC', value.time_zone, ...zones])].map(z => [z, z])} /></div>
    <div class="grid gap-1.5">{days.map(([k, l]) => { const d = value[k]; return <div key={k} class="flex flex-wrap items-center gap-3 min-h-9"><div class="w-36"><Check label={<span class="font-normal">{l}</span>} disabled={disabled} checked={!!d} onChange={v => { const n = { ...value }; if (v) n[k] = { start: 0, end: 86400000 }; else delete n[k]; onChange(n) }} /></div>{d && <><input type="time" aria-label={l + ' from'} class="input !w-32" disabled={disabled} value={hm(d.start)} onChange={e => onChange({ ...value, [k]: { ...d, start: un(e.currentTarget.value) } })} /><span>to</span><input type="time" aria-label={l + ' to'} class="input !w-32" disabled={disabled} value={d.end >= 86400000 ? '23:59' : hm(d.end)} onChange={e => onChange({ ...value, [k]: { ...d, end: e.currentTarget.value === '23:59' ? 86400000 : un(e.currentTarget.value) } })} /></>}</div> })}</div></div>
}

function Services() {
  const s = useSection('services')
  return <Data q={s.q}>{() => s.value && <Section title="Blocked services" about="Blocks well-known apps and sites for everyone. Individual clients can have their own selection."><Overridden s={s} /><ServicePicker ids={s.value.ids} disabled={!can('operator')} onChange={ids => s.set({ ...s.value, ids })} />
    <h3 class="mt-5 mb-1">Pause blocking at these times</h3><p class="hint mb-3">Services are reachable during the selected hours.</p><SchedulePicker value={s.value.schedule} disabled={!can('operator')} onChange={schedule => s.set({ ...s.value, schedule })} /><SaveBar s={s} /></Section>}</Data>
}

export const engines: [string, string][] = [['google', 'Google'], ['youtube', 'YouTube'], ['bing', 'Bing'], ['duckduckgo', 'DuckDuckGo'], ['ecosia', 'Ecosia'], ['pixabay', 'Pixabay'], ['yandex', 'Yandex']]
function Safety() {
  const s = useSection('safety')
  return <Data q={s.q}>{() => s.value && <Section title="Safe browsing and search"><Overridden s={s} />
    <Notice t="off" title="The first two options use an online service">AdGuard Home checks names against AdGuard's servers by sending part of a hash of the name, not the name itself. Leave them off if nothing may leave your network, and use threat lists instead.</Notice>
    <div class="grid gap-4"><Check label="Check for malware and phishing online" checked={s.value.safebrowsing} onChange={safebrowsing => s.set({ ...s.value, safebrowsing })} /><Check label="Block adult content online" checked={s.value.parental} onChange={parental => s.set({ ...s.value, parental })} />
      <Check label="Force safe search" hint="Works locally, by redirecting to the safe version of each search engine." checked={s.value.safesearch.enabled} onChange={enabled => s.set({ ...s.value, safesearch: { ...s.value.safesearch, enabled } })} />
      {s.value.safesearch.enabled && <div class="pl-7 flex flex-wrap gap-x-6 gap-y-2">{engines.map(([k, l]) => <Check key={k} label={<span class="font-normal">{l}</span>} checked={s.value.safesearch[k]} onChange={v => s.set({ ...s.value, safesearch: { ...s.value.safesearch, [k]: v } })} />)}</div>}</div><SaveBar s={s} /></Section>}</Data>
}

function Policy() {
  const s = useSection('dns'), a = useSection('access'), c = useSection('cache'), l = useSection('logging')
  const S = (p: Any) => s.set({ ...s.value, ...p }), day = 86400000
  return <>
    <Data q={s.q}>{() => s.value && <Section title="Answers"><div class="grid sm:grid-cols-2 gap-4">
      <Select label="Reply to blocked requests with" value={s.value.blocking_mode} onChange={blocking_mode => S({ blocking_mode })} options={[['default', 'Address 0.0.0.0, or as the rule says'], ['null_ip', 'Address 0.0.0.0'], ['nxdomain', 'Name does not exist'], ['refused', 'Refused'], ['custom_ip', 'A custom address']]} /><NumberInput label="Devices remember a blocked answer for (seconds)" min={0} value={s.value.blocked_response_ttl} onChange={blocked_response_ttl => S({ blocked_response_ttl })} />
      {s.value.blocking_mode === 'custom_ip' && <><Input label="IPv4 address" mono value={s.value.blocking_ipv4 ?? ''} onChange={blocking_ipv4 => S({ blocking_ipv4 })} /><Input label="IPv6 address" mono value={s.value.blocking_ipv6 ?? ''} onChange={blocking_ipv6 => S({ blocking_ipv6 })} /></>}
      <NumberInput label="Requests per second and client" hint="0 means no limit. The health checks of this cluster need a few per second." min={0} value={s.value.ratelimit} onChange={ratelimit => S({ ratelimit })} /><Area label="Clients without a limit" rows={3} value={s.value.ratelimit_whitelist.join('\n')} onChange={v => S({ ratelimit_whitelist: v.split('\n') })} />
      {s.value.ratelimit > 0 && <><NumberInput label="IPv4 rate-limit subnet prefix" hint="32 counts each IPv4 address individually; smaller prefixes share a limit." min={0} max={32} value={s.value.ratelimit_subnet_len_ipv4} onChange={ratelimit_subnet_len_ipv4 => S({ ratelimit_subnet_len_ipv4 })} /><NumberInput label="IPv6 rate-limit subnet prefix" hint="128 counts each IPv6 address individually; smaller prefixes share a limit." min={0} max={128} value={s.value.ratelimit_subnet_len_ipv6} onChange={ratelimit_subnet_len_ipv6 => S({ ratelimit_subnet_len_ipv6 })} /></>}
      <Check label="Request DNSSEC data" checked={s.value.dnssec_enabled} onChange={dnssec_enabled => S({ dnssec_enabled })} /><Check label="Drop IPv6 lookups" hint="Only for networks where IPv6 is broken." checked={s.value.disable_ipv6} onChange={disable_ipv6 => S({ disable_ipv6 })} />
      <Check label="Send client network to upstream servers" hint="Shares part of your public address. Not useful with local recursion." checked={s.value.edns_cs_enabled} onChange={edns_cs_enabled => S(edns_cs_enabled ? { edns_cs_enabled } : { edns_cs_enabled, edns_cs_use_custom: false, edns_cs_custom_ip: '' })} />
      {s.value.edns_cs_enabled && <><Check label="Use a custom EDNS client subnet address" hint="Sends the configured address instead of the client network." checked={s.value.edns_cs_use_custom} onChange={edns_cs_use_custom => S({ edns_cs_use_custom, edns_cs_custom_ip: edns_cs_use_custom ? s.value.edns_cs_custom_ip ?? '' : '' })} />{s.value.edns_cs_use_custom && <Input label="EDNS client subnet IP address" mono value={s.value.edns_cs_custom_ip ?? ''} onChange={edns_cs_custom_ip => S({ edns_cs_custom_ip })} />}</>}</div><SaveBar s={s} /></Section>}</Data>
    <Data q={a.q}>{() => a.value && <Section title="Who may use DNS" about="IP addresses, networks such as 192.168.0.0/24, or client IDs. One per line."><div class="grid md:grid-cols-3 gap-4"><Area label="Allow only these clients" hint="Leave empty to allow everyone." value={a.value.allowed_clients.join('\n')} onChange={v => a.set({ ...a.value, allowed_clients: v.split('\n') })} /><Area label="Refuse these clients" value={a.value.disallowed_clients.join('\n')} onChange={v => a.set({ ...a.value, disallowed_clients: v.split('\n') })} /><Area label="Refuse these domains" hint="Dropped without an answer or a log entry." value={a.value.blocked_hosts.join('\n')} onChange={v => a.set({ ...a.value, blocked_hosts: v.split('\n') })} /></div>
      {lines(a.value.allowed_clients.join('\n')).length > 0 && <Notice t="warn" title="Keep 127.0.0.1 and the cluster nodes on the allowed list">Otherwise health checks fail and virtual addresses move away.</Notice>}<SaveBar s={a} /></Section>}</Data>
    <Data q={c.q}>{() => c.value && <Section title="AdGuard Home cache"><div class="grid sm:grid-cols-2 gap-4"><Check label="Keep answers in memory" checked={c.value.cache_enabled} onChange={cache_enabled => c.set({ ...c.value, cache_enabled, cache_size: cache_enabled ? c.value.cache_size || 4194304 : c.value.cache_size })} /><Check label="Answer from expired entries while refreshing" checked={c.value.cache_optimistic} onChange={cache_optimistic => c.set({ ...c.value, cache_optimistic })} /><NumberInput label="Size in MB" min={0} value={Math.round(c.value.cache_size / 1048576 * 10) / 10} onChange={v => c.set({ ...c.value, cache_size: Math.round(v * 1048576) })} /><div class="grid grid-cols-2 gap-4"><NumberInput label="Minimum TTL (s)" min={0} value={c.value.cache_ttl_min} onChange={cache_ttl_min => c.set({ ...c.value, cache_ttl_min })} /><NumberInput label="Maximum TTL (s)" hint="0: no limit" min={0} value={c.value.cache_ttl_max} onChange={cache_ttl_max => c.set({ ...c.value, cache_ttl_max })} /></div></div><SaveBar s={c} /></Section>}</Data>
    <Data q={l.q}>{() => l.value && <Section title="AdGuard Home logs and statistics" about="How long each node keeps its own records. The combined history of this application has separate limits under Settings."><div class="grid sm:grid-cols-2 gap-4"><Check label="Keep a query log" hint="Live queries depend on this log." checked={l.value.querylog.enabled} onChange={enabled => l.set({ ...l.value, querylog: { ...l.value.querylog, enabled } })} /><Check label="Hide the last part of client addresses" checked={l.value.querylog.anonymize_client_ip} onChange={anonymize_client_ip => l.set({ ...l.value, querylog: { ...l.value.querylog, anonymize_client_ip } })} /><NumberInput label="Keep the query log for (days)" min={1} value={l.value.querylog.interval / day} onChange={v => l.set({ ...l.value, querylog: { ...l.value.querylog, interval: v * day } })} /><NumberInput label="Statistics cover (days)" min={1} value={l.value.stats.interval / day} onChange={v => l.set({ ...l.value, stats: { ...l.value.stats, interval: v * day } })} />
      <Check label="Collect AdGuard Home statistics" checked={l.value.stats.enabled} onChange={enabled => l.set({ ...l.value, stats: { ...l.value.stats, enabled } })} />
      <Area label="Exclude these domains from AdGuard Home statistics" hint="One domain or pattern per line. Does not remove previously collected data." rows={3} value={l.value.stats.ignored.join('\n')} onChange={v => l.set({ ...l.value, stats: { ...l.value.stats, ignored: v.split('\n'), ignored_enabled: !!v.trim() } })} />
      <Area label="Never log these domains" rows={3} value={l.value.querylog.ignored.join('\n')} onChange={v => l.set({ ...l.value, querylog: { ...l.value.querylog, ignored: v.split('\n'), ignored_enabled: !!v.trim() } })} /></div><SaveBar s={l} /></Section>}</Data>
  </>
}

function Test() {
  const [f, set] = useState({ name: new URLSearchParams(location.search).get('name') ?? '', client: '' })
  const [r, setR] = useState<Any>(null)
  const act = useAction()
  const good = r && !String(r.reason).startsWith('Filtered')
  return <Section title="Test a domain" about="Shows what this node would do with a request, without sending it."><form class="grid sm:grid-cols-3 gap-4 items-end" onSubmit={e => { e.preventDefault(); void act.run(async () => setR(await api('GET', '/filters/check?' + new URLSearchParams(f)))) }}><Input label="Domain" mono required value={f.name} onChange={name => set({ ...f, name })} /><Input label="Client (optional)" mono value={f.client} onChange={client => set({ ...f, client })} /><div><Button type="submit" kind="primary" busy={act.busy}>Test</Button></div></form><div class="mt-4"><Problem text={act.error} />
    {r && <><p class="mb-2"><State t={good ? 'ok' : 'bad'}>{good ? 'Not blocked' : 'Blocked'}</State></p>{r.rules?.map((x: Any, i: number) => <p key={i} class="mono">{x.text}</p>)}<details class="mt-2"><summary>Full answer</summary><Json text={JSON.stringify(r)} /></details></>}</div></Section>
}
