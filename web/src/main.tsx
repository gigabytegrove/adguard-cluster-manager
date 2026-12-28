import { render } from 'preact'
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks'
import { Any, api, go, Me, setCsrf, setMe, setUnauthorized, policyID, selectPolicy, startLive, stopLive, useApi, useLinked, useLocation } from './lib'
import { Button, Glyph, Icon, Input, Link, Notice, Overlays, State } from './ui'
import { StartupSkeleton } from './skeleton'
import { Setup } from './pages/setup'
import { Overview } from './pages/overview'
import { Cluster } from './pages/cluster'
import { NodePage, Nodes } from './pages/nodes'
import { Queries } from './pages/queries'
import { Sync } from './pages/sync'
import { Records } from './pages/records'
import { Filtering } from './pages/filtering'
import { Clients } from './pages/clients'
import { Security } from './pages/security'
import { Resolvers } from './pages/resolvers'
import { VLANsPage } from './pages/networks'
import { VirtualIPs } from './pages/vips'
import { Diagnostics } from './pages/diagnostics'
import { History } from './pages/history'
import { Backups } from './pages/backups'
import { Updates } from './pages/updates'
import { Policies } from './pages/policies'
import { Settings } from './pages/settings'

const nav: [string, [string, string][]][] = [
  ['Operate', [['/', 'Overview'], ['/cluster', 'Cluster'], ['/policies', 'DNS Policies'], ['/nodes', 'Nodes'], ['/networks', 'Networks & VLANs'], ['/queries', 'Live queries'], ['/sync', 'Synchronization']]],
  ['DNS configuration', [['/records', 'DNS records'], ['/filtering', 'Filtering'], ['/clients', 'Clients'], ['/security', 'Security'], ['/resolvers', 'Resolvers'], ['/vips', 'Virtual IPs']]],
  ['Maintain', [['/diagnostics', 'Diagnostics'], ['/history', 'History'], ['/backups', 'Backups'], ['/updates', 'Updates'], ['/settings', 'Settings']]],
]

function route(path: string) {
  if (path.startsWith('/nodes/')) return <NodePage id={path.slice(7)} />
  switch (path) {
    case '/': return <Overview />
    case '/cluster': return <Cluster />
    case '/nodes': return <Nodes />
    case '/networks': return <VLANsPage />
    case '/queries': return <Queries />
    case '/sync': return <Sync />
    case '/policies': return <Policies />
    case '/records': return <Records />
    case '/filtering': return <Filtering />
    case '/clients': return <Clients />
    case '/security': return <Security />
    case '/resolvers': return <Resolvers />
    case '/vips': return <VirtualIPs />
    case '/diagnostics': return <Diagnostics />
    case '/history': return <History />
    case '/backups': return <Backups />
    case '/updates': return <Updates />
    case '/settings': return <Settings />
  }
  return <Notice t="off" title="There is no page at this address"><Link to="/">Go to the overview</Link></Notice>
}

function toggleTheme() {
  const dark = document.documentElement.dataset.theme ? document.documentElement.dataset.theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches
  const t = dark ? 'light' : 'dark'
  document.documentElement.dataset.theme = t
  try { localStorage.setItem('theme', t) } catch { /* the choice lasts for this visit */ }
}

// StatusLine keeps the four facts that matter most visible on every page.
function StatusLine() {
  const q = useApi<Any>('/cluster', ['cluster', 'config', 'sync', 'status', 'vip'], 30000)
  const linked = useLinked()
  if (!q.data) return <span class="text-dim">{q.error ? <State t="bad">This node does not answer</State> : 'Connecting…'}</span>
  const c = q.data.cluster, leader = q.data.nodes.find((n: Any) => n.leader)
  return <div class="flex items-center gap-x-5 min-w-0 whitespace-nowrap">
    <span class="font-semibold truncate max-sm:hidden">{c.name}</span>
    {q.error || !linked ? <State t="warn">Reconnecting<span class="max-sm:sr-only"> to this node</span></State>
      : c.writable ? <State t={c.votersOnline < c.voters ? 'warn' : 'ok'}>{c.votersOnline} of {c.voters}<span class="max-sm:sr-only"> voters</span> online</State>
        : <State t="bad">No majority<span class="max-sm:sr-only">, changes paused</span></State>}
    <span class="text-dim hidden sm:inline">Leader {leader ? leader.name : 'none'}</span>
    <span class="text-dim hidden sm:inline">Revision {c.revision}</span>
  </div>
}

function Shell({ me, onOut }: { me: Me; onOut: () => void }) {
  const { path } = useLocation()
  const [open, setOpen] = useState(false)
  const [pal, setPal] = useState(false)
  const connected = useLinked()
  useEffect(() => { const k = (e: KeyboardEvent) => { if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); setPal(v => !v) } }; addEventListener('keydown', k); return () => removeEventListener('keydown', k) }, [])
  const cfg = useApi<Any>('/config', ['config'])
  const policies=useApi<Any>('/policies',['config','cluster'],30000)
  const selected=policies.data?.policies.find((p:Any)=>p.id===policyID())
  useEffect(()=>{if(policies.data&&!selected)selectPolicy('default')},[policies.data,selected])
  const pend = Object.values(cfg.data?.pending ?? {}).filter((p: Any) => p.status === 'open').length
  useEffect(() => { setOpen(false) }, [path])
  useEffect(() => { startLive(); return stopLive }, [])
  const base = path.startsWith('/nodes/') ? '/nodes' : path
  return <div class="min-h-dvh lg:grid lg:grid-cols-[14.5rem_minmax(0,1fr)]">
    <a href="#main" class="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:m-2 btn btn-primary">Skip to content</a>
    <aside class={'lg:flex flex-col lg:sticky lg:top-0 lg:h-dvh lg:overflow-y-auto bg-side text-sideink ' + (open ? 'flex' : 'hidden')}>
      <div class="flex items-center gap-3 px-5 pt-5 pb-4 max-lg:hidden"><Mark size={36} /><span class="font-bold leading-[1.15] text-white text-[1.08rem]">AdGuard<br />Cluster Manager</span></div>
      <nav id="nav" aria-label="Main" class="px-3 pb-6 flex-1 max-lg:pt-3 max-lg:grid max-lg:grid-cols-2 sm:max-lg:grid-cols-3 max-lg:gap-x-2">{nav.map(([g, items]) => <div key={g} class="mb-3.5"><p class="px-3 pb-1 text-[.88rem] opacity-65">{g}</p>
        {items.map(([to, l]) => <a key={to} href={to} class="nav" aria-current={base === to ? 'page' : undefined} onClick={e => { if (!e.ctrlKey && !e.metaKey) { e.preventDefault(); go(to) } }}><Glyph n={to} size={19} /><span class="flex-1">{l}</span>
          {to === '/sync' && pend > 0 && <span class="bg-copper text-side px-1.5 rounded text-[.85rem] font-bold" aria-label={`${pend} waiting for review`}>{pend}</span>}</a>)}</div>)}</nav>
      <p class="px-5 pb-4 text-[.86rem] opacity-65 max-lg:hidden">Version {me.version}<br />By Gigabyte Grove</p>
    </aside>
    <div class="min-w-0 flex flex-col min-h-dvh">
      <header class="sticky top-0 z-20 bg-surface/90 backdrop-blur border-b border-line px-4 lg:px-8 h-14 flex items-center justify-between gap-3">
        <div class="flex items-center gap-3 min-w-0"><button class="lg:hidden p-1.5 -ml-1.5" aria-label="Menu" aria-expanded={open} aria-controls="nav" onClick={() => setOpen(!open)}><Icon n={open ? 'close' : 'menu'} size={20} /></button><StatusLine /></div>
        <div class="flex items-center gap-1.5 shrink-0">
          <button class="flex items-center gap-2 h-9 px-3 rounded border border-line bg-sunken text-dim hover:border-line2" onClick={() => setPal(true)}><Glyph n="search" size={17} /><span class="sr-only xl:not-sr-only xl:!pr-6">Go to page or node</span><kbd class="hidden xl:inline font-sans text-[.82rem] border border-line rounded px-1.5 bg-surface">Ctrl K</kbd></button>
          <button class="p-2 rounded hover:bg-sunken" aria-label="Switch between light and dark" onClick={toggleTheme}><Icon n="theme" /></button>
          <Link to="/settings?tab=account" class="hidden sm:grid place-items-center size-9 rounded-full bg-tint text-accent font-bold no-underline uppercase">{me.user[0]}<span class="sr-only">{me.user}, your account</span></Link>
          <Button kind="quiet" small onClick={async () => { try { await api('POST', '/auth/logout') } finally { onOut() } }}>Sign out</Button>
        </div>
      </header>
      {!connected && <div role="status" aria-live="polite" class="border-b border-line bg-sunken px-4 lg:px-8 py-3">
        <div class="flex items-center gap-3">
          <State t="warn">Reconnecting</State>
          <div>
            <p class="font-semibold">Management connection interrupted</p>
            <p class="text-dim text-sm">Showing the last available information. DNS may still be working. AGCM will reconnect automatically; do not restart an update.</p>
          </div>
        </div>
      </div>}
      <main id="main" tabIndex={-1} class="flex-1 px-4 lg:px-8 py-7 max-w-[100rem] w-full mx-auto outline-none" key={path}>{['/','/records','/filtering','/clients','/security','/resolvers','/sync','/history','/backups'].includes(base)&&policies.data&&<div class="flex flex-wrap items-center gap-3 mb-5 pb-3 border-b border-line">
        <label class="font-semibold" for="active-policy">DNS policy</label><select id="active-policy" class="input !w-auto max-w-full" value={policyID()} onChange={e=>{const id=e.currentTarget.value;if(window.confirm('Switch DNS policy? Unsaved changes on this page will be discarded.'))selectPolicy(id);else e.currentTarget.value=policyID()}}>{policies.data.policies.map((p:Any)=><option key={p.id} value={p.id}>{p.name}</option>)}</select>
        {selected&&<span class="hint">{selected.nodes.length} nodes · revision {selected.revision}</span>}<Link to="/policies">Manage DNS policies</Link>
      </div>}{route(path)}</main>
      <footer class="px-4 lg:px-8 py-4 text-dim text-[.9rem]">An independent project. Not affiliated with AdGuard.</footer>
    </div>
    {pal && <Palette close={() => setPal(false)} />}
  </div>
}

const Mark = ({ size }: { size: number }) => <img src="/icon.svg" alt="" width={size} height={size} />

// Palette jumps to any page, node or filter list from the keyboard.
function Palette({ close }: { close: () => void }) {
  const nodes = useApi<Any[]>('/nodes'), r = useRef<HTMLDialogElement>(null)
  const [q, setQ] = useState(''), [at, setAt] = useState(0)
  useLayoutEffect(() => { const d = r.current!; d.showModal(); return () => d.close() }, [])
  const extra: [string, string, string][] = [['/filtering?tab=rules', 'Custom rules', '/filtering'], ['/filtering?tab=services', 'Blocked services', '/filtering'], ['/filtering?tab=test', 'Test a domain', '/filtering'], ['/filtering?tab=policy', 'DNS policy and access', '/filtering'], ['/sync?tab=review', 'Review direct changes', '/sync'], ['/history?tab=audit', 'Who did what', '/history'], ['/settings?tab=notify', 'Notifications', '/settings'], ['/settings?tab=users', 'Users and API tokens', '/settings'], ['/settings?tab=account', 'Your account', '/settings']]
  const all: [string, string, string][] = [...nav.flatMap(g => g[1].map(([to, l]) => [to, l, to] as [string, string, string])), ...extra, ...(nodes.data ?? []).map(n => ['/nodes/' + n.id, 'Node ' + n.name, '/nodes'] as [string, string, string])]
  const s = q.toLowerCase().trim(), list = all.filter(x => x[1].toLowerCase().includes(s))
  if (/^[^\s]+\.[^\s]+$/.test(s)) list.push(['/queries?domain=' + encodeURIComponent(s), `Requests for ${s}`, '/queries'], ['/filtering?tab=test&name=' + encodeURIComponent(s), `Is ${s} blocked?`, '/filtering'])
  const pick = (i: number) => { if (list[i]) { close(); go(list[i][0]) } }
  return <dialog ref={r} aria-label="Go to" onCancel={e => { e.preventDefault(); close() }} onClick={e => { if (e.target === r.current) close() }} class="!mt-[12vh] w-[min(36rem,calc(100vw-1.5rem))]"><div class="flex items-center gap-3 px-4 border-b border-line"><Glyph n="search" class="text-dim" /><input class="w-full h-14 bg-transparent outline-none text-[1.1rem]" role="combobox" aria-expanded="true" aria-controls="pal" aria-activedescendant={'pal' + at} placeholder="Page, node or domain" value={q} autofocus onInput={e => { setQ(e.currentTarget.value); setAt(0) }} onKeyDown={e => { if (e.key === 'ArrowDown') { e.preventDefault(); setAt(Math.min(list.length - 1, at + 1)) } else if (e.key === 'ArrowUp') { e.preventDefault(); setAt(Math.max(0, at - 1)) } else if (e.key === 'Enter') pick(at) }} /></div>
    <ul id="pal" role="listbox" class="max-h-[50vh] overflow-y-auto p-2">{list.map((x, i) => <li key={x[0]} id={'pal' + i} role="option" aria-selected={i === at} ref={el => { if (i === at) el?.scrollIntoView({ block: 'nearest' }) }} class={'flex items-center gap-3 px-3 py-2 rounded cursor-pointer ' + (i === at ? 'bg-tint text-ink' : '')} onPointerMove={() => setAt(i)} onClick={() => pick(i)}><Glyph n={x[2]} size={18} class="text-accent" />{x[1]}</li>)}{!list.length && <li class="px-3 py-4 text-dim">Nothing matches. Type a full domain to search the requests for it.</li>}</ul></dialog>
}

function Login({ onIn }: { onIn: () => void }) {
  const [f, set] = useState({ user: '', password: '', code: '' })
  const [mfa, setMfa] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => { document.title = 'Sign in – AdGuard Cluster Manager' }, [])
  const submit = async (e: Event) => {
    e.preventDefault(); setBusy(true); setError('')
    try {
      const r = await api<Any>('POST', '/auth/login', f)
      if (r.mfa) setMfa(true); else onIn()
    } catch (e) { setError((e as Error).message) } finally { setBusy(false) }
  }
  return <main class="min-h-dvh grid lg:grid-cols-[1.1fr_1fr]"><div class="bg-side text-white hidden lg:grid place-items-center overflow-hidden"><LoginArt /></div><form onSubmit={submit} class="w-full max-w-sm p-6 grid gap-4 m-auto">
    <div class="mb-2"><Mark size={52} /><h1 class="mt-4">Sign in</h1><p class="text-dim">AdGuard Cluster Manager</p></div>
    {error && <div role="alert" class="text-err">{error}</div>}
    {!mfa ? <><Input label="User name" value={f.user} onChange={user => set({ ...f, user })} autocomplete="username" required autofocus />
      <Input label="Password" type="password" value={f.password} onChange={password => set({ ...f, password })} autocomplete="current-password" required /></>
      : <Input label="Code from your authenticator app" hint="You can also use one of your recovery codes." value={f.code} onChange={code => set({ ...f, code })} autocomplete="one-time-code" required autofocus mono />}
    <Button kind="primary" type="submit" busy={busy}>Sign in</Button>
    {!mfa && <p class="hint">Forgot the password? On any node, run <span class="mono">sudo agcm reset-password</span>.</p>}
  </form></main>
}

// Three nodes sharing one address: what this software does, as a picture.
const LoginArt = () => <svg viewBox="0 0 520 420" class="w-[min(34rem,80%)]" aria-hidden="true">{[90, 210, 330].map((y, i) => <g key={y}><path d={`M120 210C200 210 200 ${y} 290 ${y}`} fill="none" stroke="var(--leaf)" stroke-width="2.500" class="flow" style={`animation-duration:${6 + i}s`} /><path d={`M430 ${y}C470 ${y} 470 210 500 210`} fill="none" stroke="var(--leaf)" stroke-width="2" class="flow" style={`animation-duration:${8 - i}s`} opacity=".6" /><rect x="290" y={y - 34} width="140" height="68" rx="12" fill="var(--side2)" stroke="var(--leaf)" stroke-opacity=".5" /><circle cx="318" cy={y} r="8" fill={i === 1 ? '#E9A66B' : 'var(--leaf)'} /><path d={`M340 ${y - 9}h66M340 ${y + 9}h42`} stroke="var(--sideink)" stroke-width="5" stroke-linecap="round" opacity=".55" /></g>)}<rect x="20" y="170" width="100" height="80" rx="14" fill="#E9A66B" /><path d="M44 196h52M44 212h52M44 228h30" stroke="var(--side)" stroke-width="6" stroke-linecap="round" /></svg>

function App() {
  const [state, set] = useState<'load' | 'setup' | 'login' | 'in' | 'down'>('load')
  const [me, putMe] = useState<Me | null>(null)
  const start = async () => {
    try {
      const s = await api<Any>('GET', '/setup/status')
      if (s.needed || s.busy || (s.recoveryRequired && !s.verifiedMember)) { set('setup'); return }
      const m = await api<Any>('GET', '/auth/me')
      setCsrf(m.csrf); setMe(m); putMe(m); set('in')
    } catch (e) {
      set((e as { status?: number }).status === 401 ? 'login' : 'down')
    }
  }
  useEffect(() => { setUnauthorized(() => { stopLive(); set('login') }); void start() }, [])
  useEffect(() => { if (state !== 'down') return; const t = setInterval(start, 5000); return () => clearInterval(t) }, [state])
  return <>
    {state === 'load' && <StartupSkeleton />}
    {state === 'down' && <main class="p-6 max-w-2xl"><Notice t="bad" title="The cluster manager on this node does not answer">DNS is separate and may still be working. Trying again every few seconds. You can also open the interface on another node.</Notice></main>}
    {state === 'setup' && <Setup onDone={() => { go('/', true); void start() }} />}
    {state === 'login' && <Login onIn={() => void start()} />}
    {state === 'in' && me && <Shell me={me} onOut={() => { stopLive(); setMe(null); set('login') }} />}
    <Overlays />
  </>
}

// Wide tables scroll sideways on small screens; they must be reachable with the keyboard then.
let queued = 0
const scrollers = () => { queued = 0; document.querySelectorAll<HTMLElement>('.overflow-x-auto:not(.tabs)').forEach(e => { if (e.scrollWidth > e.clientWidth) { e.tabIndex = 0; e.setAttribute('role', 'group'); e.setAttribute('aria-label', 'Scrolls sideways') } else if (e.tabIndex === 0) { e.removeAttribute('tabindex'); e.removeAttribute('role'); e.removeAttribute('aria-label') } }) }
const later = () => { queued ||= requestAnimationFrame(scrollers) }
new MutationObserver(later).observe(document.body, { childList: true, subtree: true }); addEventListener('resize', later)
render(<App />, document.getElementById('app')!)

