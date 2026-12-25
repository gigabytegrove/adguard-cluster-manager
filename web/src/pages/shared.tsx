import { useEffect, useRef, useState } from 'preact/hooks'
import { Any, go, ms, num } from '../lib'
import { Glyph, State, Tone } from '../ui'

export function nodeHealth(n: Any): [Tone, string] {
  if (!n.online) return n.live || n.seenAt ? ['bad', 'Offline'] : ['wait', 'Not reached yet']
  if (n.maintenance) return ['off', 'In maintenance']
  if (!n.live.agh.dnsOk) return ['bad', 'DNS failing']
  if (n.live.resolver.managed && !n.live.resolver.ok) return ['warn', 'Resolver failing']
  if (n.live.sync.status === 'failed' || n.live.sync.status === 'partial' || n.live.sync.status === 'unreachable') return ['warn', 'Sync incomplete']
  return ['ok', 'Healthy']
}
export const syncWords: Record<string, [Tone, string]> = {
  synced: ['ok', 'In sync'], applying: ['wait', 'Applying'], held: ['warn', 'Waiting for review'], partial: ['warn', 'Partly applied'], failed: ['bad', 'Failed'], unreachable: ['bad', 'AdGuard Home not reachable'], waiting: ['wait', 'Starting'],
}

const curve = (x1: number, y1: number, x2: number, y2: number) => { const m = (x1 + x2) / 2; return `M${x1} ${y1}C${m} ${y1} ${m} ${y2} ${x2} ${y2}` }

// The flow map: how a lookup travels right now, from devices through the service
// addresses to the nodes and on to the DNS hierarchy. Line weight and speed follow
// each node's share of real traffic, and broken paths are drawn broken.
export function FlowMap({ cluster, nodes, vips, rate }: { cluster: Any; nodes: Any[]; vips: Any[]; rate?: Record<string, number> }) {
  const box = useRef<HTMLDivElement>(null)
  const [w, setW] = useState(0)
  useEffect(() => { const o = new ResizeObserver(e => setW(e[0].contentRect.width)); o.observe(box.current!); return () => o.disconnect() }, [])
  const wide = w >= 860, NH = 78, G = 14, H = Math.max(nodes.length * (NH + G) - G, vips.length * 54 + 40, 190)
  const devW = 132, vipW = 158, nodeW = Math.min(340, w * .32), netW = 150
  const xV = devW + (w - devW - nodeW - netW - vipW) * .28, xN = w - netW - nodeW - (w - devW - nodeW - netW - vipW) * .36, xI = w - netW
  const ny = (i: number) => (H - (nodes.length * (NH + G) - G)) / 2 + i * (NH + G) + NH / 2, vy = (i: number) => H / 2 + (i - (vips.length - 1) / 2) * 62
  const share = (n: Any) => { const tot = nodes.reduce((a, x) => a + (x.online ? x.live?.totals?.num_dns_queries ?? 0 : 0), 0); return tot && n.online ? (n.live?.totals?.num_dns_queries ?? 0) / tot : 0 }
  const sum = Object.values(rate ?? {}).reduce((a, b) => a + b, 0), spare = cluster.votersOnline - cluster.quorum
  const link = (d: string, on: boolean, s: number, c: string, k: string) => <g key={k}><path d={d} fill="none" stroke={on ? c : 'var(--err)'} stroke-width={on ? 1.5 + s * 5 : 1.5} opacity={on ? .2 : .55} stroke-dasharray={on ? undefined : '3 6'} />{on && <path d={d} fill="none" stroke={c} stroke-width={1.6 + s * 1.6} class="flow" stroke-linecap="round" style={`animation-duration:${(9 - s * 6).toFixed(1)}s`} />}</g>
  const Card = ({ n, style }: { n: Any; style?: string }) => {
    const [t, word] = nodeHealth(n), sh = share(n)
    return <a href={'/nodes/' + n.id} onClick={e => { if (!e.ctrlKey && !e.metaKey) { e.preventDefault(); go('/nodes/' + n.id) } }} style={style} class={'group flex items-center gap-3 px-3.5 rounded-lg border bg-surface text-ink no-underline shadow-card transition-colors ' + (t === 'bad' ? 'border-err' : t === 'warn' ? 'border-warn' : 'border-line hover:border-accent')}>
      <span class={'relative grid place-items-center size-10 rounded-md shrink-0 ' + (t === 'bad' ? 'bg-errtint text-err' : t === 'ok' ? n.leader ? 'bg-accent text-accentink' : 'bg-tint text-accent' : 'bg-sunken text-dim')}><Glyph n={n.leader ? 'leader' : '/nodes'} size={22} /></span>
      <span class="min-w-0 flex-1"><span class="flex justify-between gap-2"><b class="font-bold truncate">{n.name}</b><span class="text-dim text-[.88rem] whitespace-nowrap">{n.leader ? 'Leader' : n.role === 'voter' ? 'Voter' : 'Replica'}</span></span>
        <span class="flex justify-between gap-2 text-[.9rem]"><State t={t}>{word}</State><span class="text-dim whitespace-nowrap">{n.online && n.live?.agh.dnsOk ? ms(n.live.agh.dnsUs) : ''}</span></span>
        <span class="block h-1 mt-1.5 rounded-full bg-sunken overflow-hidden" title={`${Math.round(sh * 100)}% of requests`}><span class="block h-full rounded-full bg-leaf" style={`width:${Math.max(sh * 100, sh ? 2 : 0)}%;transition:width .6s`} /></span></span></a>
  }
  const tag = (v: Any) => <><span class="font-mono font-bold text-[1.02rem]">{v.vip.address.split('/')[0]}</span><span class="block text-[.86rem]">{!v.vip.enabled ? 'switched off' : v.owners.length ? v.vip.name : 'nobody holds it'}</span></>
  return <section class="panel mb-6 overflow-hidden" aria-label="Cluster map">
    <div class="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 border-b border-line">
      <div class="flex items-center gap-3"><span class={'relative size-3 rounded-full pulse ' + (cluster.writable ? 'bg-leaf text-leaf' : 'bg-err text-err')} /><div>
        <h2>{!cluster.writable ? 'No majority. Changes are paused, DNS continues' : nodes.every(n => nodeHealth(n)[0] === 'ok') ? 'Everything is running' : 'Running, with something to look at'}</h2>
        <p class="hint">{cluster.votersOnline} of {cluster.voters} voters online, {cluster.quorum} needed. {cluster.writable && (spare > 0 ? `${spare === 1 ? 'One more' : spare + ' more'} can fail without stopping changes.` : cluster.voters === 1 ? 'With one voter there is no automatic takeover.' : 'If one more fails, changes pause.')}</p></div></div>
      <div class="flex gap-1" role="img" aria-label={`${cluster.votersOnline} of ${cluster.voters} voters online`}>{nodes.filter(n => n.role === 'voter').map(n => <span key={n.id} title={n.name} class={'h-6 w-2.5 rounded-sm ' + (n.online ? 'bg-leaf' : 'bg-err')} />)}</div>
    </div>
    <div class="p-5 bg-sunken/60"><div ref={box}>{w > 0 && (wide ? <div class="relative" style={`height:${H}px`}>
      <svg width={w} height={H} class="absolute inset-0" aria-hidden="true">
        {vips.map((v, i) => v.vip.enabled && <g key={v.vip.id}>{link(curve(devW, H / 2, xV, vy(i)), v.owners.length > 0, .35, 'var(--copper)', 'd')}{v.owners.map((o: string) => link(curve(xV + vipW, vy(i), xN, ny(nodes.findIndex(n => n.id === o))), true, .4, 'var(--copper)', o))}</g>)}
        {!vips.length && nodes.map((n, i) => link(curve(devW, H / 2, xN, ny(i)), n.online && n.live?.agh.dnsOk, share(n), 'var(--leaf)', n.id))}
        {nodes.map((n, i) => link(curve(xN + nodeW, ny(i), xI, H / 2), n.online && (n.live?.resolver.managed ? n.live.resolver.ok : n.live?.agh.dnsOk), share(n) * .6, 'var(--leaf)', n.id))}
      </svg>
      <div class="absolute grid place-items-center text-center rounded-lg bg-side text-white shadow-card" style={`left:0;width:${devW}px;top:${H / 2 - 62}px;height:124px`}><div><Glyph n="devices" size={28} class="mx-auto text-leaf" /><b class="block mt-1 font-bold">Your devices</b><span class="text-sideink text-[.9rem]">{rate ? `${sum < 10 ? sum.toFixed(1) : Math.round(sum)} per second` : 'ask for a name'}</span></div></div>
      {vips.map((v, i) => <a key={v.vip.id} href="/vips" onClick={e => { e.preventDefault(); go('/vips') }} class={'absolute rounded-md px-3 py-1.5 no-underline border shadow-card ' + (v.owners.length || !v.vip.enabled ? 'bg-coppertint text-coppertext border-copper/50' : 'bg-errtint text-err border-err')} style={`left:${xV}px;width:${vipW}px;top:${vy(i) - 26}px;height:52px`}>{tag(v)}</a>)}
      {nodes.map((n, i) => <Card key={n.id} n={n} style={`position:absolute;left:${xN}px;width:${nodeW}px;top:${ny(i) - NH / 2}px;height:${NH}px`} />)}
      <div class="absolute grid place-items-center text-center rounded-lg border border-line bg-surface shadow-card" style={`right:0;width:${netW}px;top:${H / 2 - 62}px;height:124px`}><div class="px-2"><Glyph n="globe" size={28} class="mx-auto text-accent" /><b class="block mt-1 font-bold">Root and domain servers</b></div></div>
    </div> : <div class="grid gap-3">{vips.length > 0 && <div class="grid grid-cols-2 gap-2">{vips.map(v => <div key={v.vip.id} class="rounded-md px-3 py-1.5 bg-coppertint text-coppertext border border-copper/50">{tag(v)}<span class="block text-[.86rem]">on {v.owners.map((o: string) => nodes.find(n => n.id === o)?.name).join(', ') || 'no node'}</span></div>)}</div>}{nodes.map(n => <Card key={n.id} n={n} style={`height:${NH}px`} />)}</div>)}</div></div>
  </section>
}

export const totalsOf = (nodes: Any[]) => {
  const on = nodes.filter(n => n.online && n.live?.totals)
  const s = (f: (t: Any) => number) => on.reduce((a, n) => a + f(n.live.totals), 0)
  const queries = s(t => t.num_dns_queries), blocked = s(t => t.num_blocked_filtering + t.num_replaced_safebrowsing + t.num_replaced_parental)
  const avg = queries ? on.reduce((a, n) => a + n.live.totals.avg_processing_time * n.live.totals.num_dns_queries, 0) / queries : 0
  return { queries, blocked, avg, missing: nodes.filter(n => !(n.online && n.live?.totals)) }
}
export const Meter = ({ value, max, label }: { value: number; max: number; label: string }) => {
  const p = max > 0 ? Math.min(100, 100 * value / max) : 0
  return <span class="inline-flex items-center gap-2 justify-end w-full"><span class="w-24 h-2 rounded-full bg-sunken inline-block overflow-hidden" role="img" aria-label={label}><span class={'block h-full rounded-full ' + (p > 90 ? 'bg-err' : p > 75 ? 'bg-warn' : 'bg-leaf')} style={`width:${p}%`} /></span><span class="whitespace-nowrap">{num(p)}%</span></span>
}
export const eventTone = (s: string): Tone => ({ critical: 'bad', error: 'bad', warning: 'warn', info: 'ok' } as Record<string, Tone>)[s] ?? 'off'
