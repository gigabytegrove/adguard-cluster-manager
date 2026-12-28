import type { ButtonHTMLAttributes, ComponentChildren, VNode } from 'preact'
import { useEffect, useId, useRef, useState } from 'preact/hooks'
import { Any, ApiError, go, Loaded, when } from './lib'
import { LoadingSkeleton, skeletonKind, type SkeletonKind } from './skeleton'
export { LoadingSkeleton } from './skeleton'

type Kids = { children?: ComponentChildren }

// Icons are drawn on a 16-unit grid with one stroke weight.
const paths: Record<string, string> = {
  ok: 'M3 8.5 6.5 12 13 4.5', bad: 'M4 4l8 8M12 4l-8 8', warn: 'M8 2.5 14.5 13.5h-13zM8 6.5v3.2M8 11.6v.2', off: 'M3 8h10', wait: 'M8 4.5V8l2.5 1.5M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12',
  bang: 'M8 3v6M8 12.6v.1', menu: 'M2 4h12M2 8h12M2 12h12', close: 'M4 4l8 8M12 4l-8 8', plus: 'M8 3v10M3 8h10', trash: 'M3 4.5h10M6 4.5V3h4v1.5M4.5 4.5 5 13h6l.5-8.5', edit: 'M3 13l.6-2.8L11 2.8 13.2 5 5.8 12.4z',
  pause: 'M5.5 3.5v9M10.5 3.5v9', play: 'M5 3.5 12 8l-7 4.5z', chevron: 'M6 3.5 10.5 8 6 12.5', up: 'M8 13V3.5M4 7l4-4 4 4', down: 'M8 3v9.5M4 9l4 4 4-4', copy: 'M5.5 5.5h7v8h-7zM3.5 10.5v-8h7', theme: 'M8 2a6 6 0 1 0 0 12zM8 2a6 6 0 0 1 0 12',
}
export function Icon({ n, size = 16, class: c = '' }: { n: string; size?: number; class?: string }) {
  return <svg width={size} height={size} viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width={size < 12 ? 3 : 1.6} stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" class={'shrink-0 ' + c}><path d={paths[n]} /></svg>
}

// Larger navigation and page icons on a 24-unit grid.
const big: Record<string, string> = {
  '/policies':'M4 5h16M4 12h16M4 19h16M8 3v4M16 10v4M10 17v4',
  '/': 'M4 13h6V4H4zM14 20h6v-9h-6zM4 20h6v-3H4zM14 7h6V4h-6z', '/cluster': 'M12 8a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5M5.5 21a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5M18.5 21a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5M10.8 7.8 6.8 16M13.2 7.8l4 8.2M8 18.5h8', '/nodes': 'M4 4h16v6H4zM4 14h16v6H4zM8 7h.01M8 17h.01M12 7h4M12 17h4', '/queries': 'M3 12h4l2.5-7 5 14 2.500-7H21', '/sync': 'M4 9a8 8 0 0 1 14-3l2 2M20 4v4h-4M20 15a8 8 0 0 1-14 3l-2-2M4 20v-4h4',
  '/records': 'M5 3h11l3 3v15H5zM9 9h6M9 13h6M9 17h4', '/filtering': 'M3 5h18l-7 8.500V20l-4-2v-4.500z', '/clients': 'M4 5h12v9H4zM2 18h12M17 10h5v10h-5zM19.500 17h.01', '/security': 'M12 3l8 3v6c0 4.500-3.300 7.700-8 9-4.700-1.300-8-4.500-8-9V6zM8.500 12l2.500 2.500 4.500-5', '/resolvers': 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18M3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18', '/networks': 'M3 4h18v6H3zM3 14h8v6H3zM13 14h8v6h-8zM12 10v2M7 12h10M7 12v2M17 12v2', '/vips': 'M12 21s7-6 7-11.500a7 7 0 0 0-14 0C5 15 12 21 12 21M12 12a2.500 2.500 0 1 0 0-5 2.500 2.500 0 0 0 0 5',
  '/diagnostics': 'M6 3v6a4 4 0 0 0 8 0V3M4 3h4M12 3h4M10 13v3a4.500 4.500 0 0 0 9 0v-2M19 14a2 2 0 1 0 0-4 2 2 0 0 0 0 4', '/history': 'M4 12a8 8 0 1 0 2.500-5.800L4 8.500M4 4v4.500h4.500M12 8v4.500l3 2', '/backups': 'M4 4h16v5H4zM5.500 9v11h13V9M10 13h4', '/updates': 'M12 3v12M7 10l5 5 5-5M4 20h16', '/settings': 'M4 7h9M17 7h3M4 17h3M11 17h9M15 9.500a2.500 2.500 0 1 0 0-5 2.500 2.500 0 0 0 0 5M9 19.500a2.500 2.500 0 1 0 0-5 2.500 2.500 0 0 0 0 5',
  search: 'M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14M16 16l5 5', block: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18M5.700 5.700l12.600 12.600', clock: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18M12 7v5l3 2', leader: 'M4 8l4 4 4-7 4 7 4-4-2 11H6z', devices: 'M3 5h13v9H3zM1.500 18h11M16 9h6v11h-6z', globe: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18M3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18',
}
export const Glyph = ({ n, size = 20, class: c = '' }: { n: string; size?: number; class?: string }) =>
  <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.700" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" class={'shrink-0 ' + c}><path d={big[n]} /></svg>

export type Tone = 'ok' | 'warn' | 'bad' | 'off' | 'wait'
const toneClass: Record<Tone, string> = { ok: 'text-ok', warn: 'text-warn', bad: 'text-err', off: 'text-dim', wait: 'text-dim' }
// State is always an icon plus words, never colour alone.
export const State = ({ t, children }: { t: Tone } & Kids) =>
  <span class={'inline-flex items-start gap-1.5 text-left ' + toneClass[t]}><span class="dot bg-current"><Icon n={t === 'warn' ? 'bang' : t} size={9} class="text-surface" /></span><span class="font-medium">{children}</span></span>

export function Page({ title, about, actions, children }: { title: string; about?: ComponentChildren; actions?: ComponentChildren } & Kids) {
  useEffect(() => { document.title = title + ' – AdGuard Cluster Manager' }, [title])
  const key = '/' + location.pathname.split('/')[1]
  return <div class="rise">
    <header class="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 mb-6">
      <div class="flex gap-4 items-center max-w-[50rem]">{big[key] && <span class="hidden sm:grid place-items-center size-12 rounded-lg bg-accent text-accentink shadow-card"><Glyph n={key} size={25} /></span>}<div><h1>{title}</h1>{about && <p class="text-dim mt-0.5">{about}</p>}</div></div>
      {actions && <div class="flex flex-wrap gap-2">{actions}</div>}
    </header>
    {children}
  </div>
}

export function Section({ title, about, actions, children, flush }: { title: string; about?: ComponentChildren; actions?: ComponentChildren; flush?: boolean } & Kids) {
  return <section class="panel mb-6 overflow-hidden">
    <div class="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 px-5 pt-4 pb-3">
      <div class="max-w-[46rem]"><h2>{title}</h2>{about && <p class="hint mt-0.5">{about}</p>}</div>
      {actions && <div class="flex flex-wrap gap-2 items-center">{actions}</div>}
    </div>
    <div class={'overflow-x-auto ' + (flush ? 'border-t border-line' : 'px-5 pb-5 pt-1')}>{children}</div>
  </section>
}

export function Button({ kind, small, busy, children, class: c = '', ...p }: { kind?: 'primary' | 'danger' | 'quiet'; small?: boolean; busy?: boolean } & Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'class'> & { class?: string; disabled?: boolean; type?: 'button' | 'submit' } & Kids) {
  return <button type="button" {...(p as Any)} disabled={p.disabled || busy} aria-busy={busy} class={`btn ${kind ? 'btn-' + kind : ''} ${small ? 'btn-sm' : ''} ${c}`}>{children}</button>
}

export const Link = ({ to, children, class: c }: { to: string; class?: string } & Kids) =>
  <a href={to} class={c} onClick={e => { if (!e.ctrlKey && !e.metaKey && !e.shiftKey && e.button === 0) { e.preventDefault(); go(to) } }}>{children}</a>

export function Field({ label, hint, error, children }: { label: string; hint?: ComponentChildren; error?: string; children: (id: string, desc?: string) => VNode<Any> }) {
  const id = useId()
  return <div class="min-w-0">
    <label for={id} class="block font-medium mb-1">{label}</label>
    {children(id, hint || error ? id + 'd' : undefined)}
    {(hint || error) && <p id={id + 'd'} class={error ? 'text-err text-[.93rem] mt-1' : 'hint mt-1'}>{error || hint}</p>}
  </div>
}

type InP = { label: string; hint?: ComponentChildren; value: string | number; onChange: (v: string) => void; type?: string; min?: number; max?: number; placeholder?: string; mono?: boolean; disabled?: boolean; autocomplete?: string; required?: boolean; autofocus?: boolean }
export const Input = ({ label, hint, value, onChange, mono, autofocus, ...p }: InP) => <Field label={label} hint={hint}>{(id, d) =>
  <input id={id} aria-describedby={d} class={'input ' + (mono ? 'font-mono' : '')} value={value} onInput={e => onChange(e.currentTarget.value)} spellcheck={false} autofocus={autofocus} {...(p as Any)} />}</Field>
export const NumberInput = ({ value, onChange, ...p }: Omit<InP, 'onChange' | 'value'> & { value: number; onChange: (v: number) => void }) =>
  <Input {...p} type="number" value={Number.isNaN(value) ? '' : value} onChange={v => onChange(v === '' ? NaN : Number(v))} />
export const Area = ({ label, hint, value, onChange, rows = 6, placeholder, disabled }: { label: string; hint?: ComponentChildren; value: string; onChange: (v: string) => void; rows?: number; placeholder?: string; disabled?: boolean }) =>
  <Field label={label} hint={hint}>{(id, d) => <textarea id={id} aria-describedby={d} class="input" rows={rows} value={value} placeholder={placeholder} disabled={disabled} spellcheck={false} onInput={e => onChange(e.currentTarget.value)} />}</Field>
export const Select = ({ label, hint, value, onChange, options, disabled }: { label: string; hint?: ComponentChildren; value: string; onChange: (v: string) => void; options: [string, string][]; disabled?: boolean }) =>
  <Field label={label} hint={hint}>{(id, d) => <select id={id} aria-describedby={d} class="input" value={value} disabled={disabled} onChange={e => onChange(e.currentTarget.value)}>{options.map(([v, l]) => <option value={v} key={v}>{l}</option>)}</select>}</Field>

export function Check({ label, hint, checked, onChange, disabled }: { label: ComponentChildren; hint?: ComponentChildren; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }) {
  const id = useId()
  return <div class="flex gap-2.5 items-start">
    <input id={id} type="checkbox" role={typeof label === 'string' ? 'switch' : undefined} class={typeof label === 'string' ? 'switch' : 'mt-[.2em] size-[1.1em] shrink-0'} style="accent-color:var(--accent)" checked={checked} disabled={disabled} aria-describedby={hint ? id + 'd' : undefined} onChange={e => onChange(e.currentTarget.checked)} />
    <div><label for={id} class="font-medium">{label}</label>{hint && <p id={id + 'd'} class="hint">{hint}</p>}</div>
  </div>
}

// Data wrapper that covers loading, error, empty and stale states.
export function Data<T>({ q, children, empty, skeleton = 'section' }: { q: Loaded<T>; children: (d: T) => ComponentChildren; empty?: ComponentChildren; skeleton?: SkeletonKind | 'page' }) {
  if (!q.data) return q.error
    ? <Notice t="bad" title="This could not be loaded">{q.error} <Button small onClick={() => void q.reload()} class="mt-2">Try again</Button></Notice>
    : <LoadingSkeleton kind={skeleton === 'page' ? skeletonKind(location.pathname) : skeleton} />
  return <>
    {q.error && <Notice t="warn" title={'Showing data from ' + when(q.at, true)}>{q.error}</Notice>}
    {empty && Array.isArray(q.data) && !q.data.length ? <Empty>{empty}</Empty> : children(q.data)}
  </>
}

export const Empty = ({ children }: Kids) => <div class="px-4 py-7 text-dim max-w-[44rem]">{children}</div>

export function Notice({ t, title, children, actions }: { t: Tone; title: string; actions?: ComponentChildren } & Kids) {
  const c = { ok: 'bg-tint border-accent/40', warn: 'bg-warntint border-warn/40', bad: 'bg-errtint border-err/40', off: 'bg-surface border-line', wait: 'bg-surface border-line' }[t]
  return <div role={t === 'bad' ? 'alert' : 'status'} class={'border rounded-md px-4 py-3 mb-5 flex flex-wrap justify-between gap-3 ' + c}>
    <div class="max-w-[52rem] min-w-0"><p class={'font-semibold flex gap-2 items-start'}><span class={'dot bg-current ' + toneClass[t]}><Icon n={t === 'warn' ? 'bang' : t} size={9} class="text-surface" /></span>{title}</p>{children && <div class="mt-0.5 [overflow-wrap:anywhere]">{children}</div>}</div>
    {actions && <div class="flex gap-2 items-start">{actions}</div>}
  </div>
}

export function Missing({ items }: { items: Any[] }) {
  if (!items?.length) return null
  return <Notice t="warn" title={'No answer from ' + items.map(m => m.name).join(', ')}>What you see does not include {items.length > 1 ? 'these nodes' : 'this node'}. That is missing data, not an absence of activity.</Notice>
}

// Dialogs and messages
export function Dialog({ title, onClose, children, wide, footer }: { title: string; onClose: () => void; wide?: boolean; footer?: ComponentChildren } & Kids) {
  const r = useRef<HTMLDialogElement>(null)
  const id = useId()
  useEffect(() => { const d = r.current!; d.showModal(); return () => d.close() }, [])
  return <dialog ref={r} aria-labelledby={id} onCancel={e => { e.preventDefault(); onClose() }} class={(wide ? 'w-[min(66rem,calc(100vw-1.5rem))]' : 'w-[min(36rem,calc(100vw-1.5rem))]') + ' max-h-[calc(100dvh-2rem)]'}>
    <div class="flex flex-col max-h-[calc(100dvh-2rem)]">
      <div class="flex justify-between items-start gap-4 px-5 pt-4 pb-3 border-b border-line"><h2 id={id}>{title}</h2><button type="button" class="p-1 -m-1" aria-label="Close" onClick={onClose}><Icon n="close" /></button></div>
      <div class="px-5 py-4 overflow-y-auto grid gap-4">{children}</div>
      {footer && <div class="px-5 py-3 border-t border-line flex flex-wrap justify-end gap-2">{footer}</div>}
    </div>
  </dialog>
}

let pushToast: (m: string, t: Tone) => void = () => {}
export const toast = (m: string, t: Tone = 'ok') => pushToast(m, t)
let askFn: (q: Question) => void = () => {}
interface Question { title: string; body: ComponentChildren; action: string; danger?: boolean; run: () => Promise<unknown> | unknown }
export const confirmThen = (q: Question) => askFn(q)

export function Overlays() {
  const [list, set] = useState<{ id: number; m: string; t: Tone }[]>([])
  const [q, setQ] = useState<Question | null>(null)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => {
    let n = 0
    pushToast = (m, t) => { const id = ++n; set(l => [...l.slice(-3), { id, m, t }]); setTimeout(() => set(l => l.filter(x => x.id !== id)), t === 'bad' ? 10000 : 5000) }
    askFn = x => { setErr(''); setQ(x) }
  }, [])
  return <>
    <div aria-live="polite" class="fixed z-50 bottom-4 right-4 left-4 sm:left-auto sm:w-96 grid gap-2">
      {list.map(x => <div key={x.id} class="panel border-line2 px-3.5 py-2.5 flex gap-2 justify-between shadow-pop rise"><State t={x.t}><span class="text-ink [overflow-wrap:anywhere]">{x.m}</span></State><button aria-label="Dismiss" onClick={() => set(l => l.filter(y => y.id !== x.id))}><Icon n="close" /></button></div>)}
    </div>
    {q && <Dialog title={q.title} onClose={() => !busy && setQ(null)} footer={<>
      <Button onClick={() => setQ(null)} disabled={busy}>Cancel</Button>
      <Button kind={q.danger ? 'danger' : 'primary'} busy={busy} onClick={async () => { setBusy(true); setErr(''); try { await q.run(); setQ(null) } catch (e) { setErr((e as Error).message) } finally { setBusy(false) } }}>{q.action}</Button></>}>
      <div>{q.body}</div>{err && <Notice t="bad" title="That did not work">{err}</Notice>}
    </Dialog>}
  </>
}

// useAction runs a change with a busy state and reports the outcome.
export function useAction() {
  const [busy, set] = useState(false)
  const [error, setError] = useState('')
  const run = async (f: () => Promise<unknown>, done?: string) => {
    set(true); setError('')
    try { await f(); if (done) toast(done); return true }
    catch (e) { setError((e as Error).message); return false }
    finally { set(false) }
  }
  return { busy, error, run, conflict: (e: unknown) => e instanceof ApiError && e.status === 409 }
}
export const Problem = ({ text }: { text: string }) => text ? <Notice t="bad" title="That did not work">{text}</Notice> : null

export function Tabs({ tabs, value, onChange }: { tabs: [string, string][]; value: string; onChange: (v: string) => void }) {
  const key = (e: KeyboardEvent, i: number) => {
    const d = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
    if (!d) return
    const n = (i + d + tabs.length) % tabs.length
    onChange(tabs[n][0]);
    ((e.currentTarget as HTMLElement).parentElement!.children[n] as HTMLElement).focus()
  }
  return <div role="tablist" class="tabs">{tabs.map(([k, l], i) =>
    <button key={k} role="tab" class="tab" aria-selected={value === k} tabIndex={value === k ? 0 : -1} onClick={() => onChange(k)} onKeyDown={e => key(e as Any, i)}>{l}</button>)}</div>
}

export const Facts = ({ items, cols = 2 }: { items: [string, ComponentChildren][]; cols?: number }) =>
  <dl class={'grid gap-x-8 ' + (cols === 1 ? '' : cols === 3 ? 'sm:grid-cols-2 xl:grid-cols-3' : 'sm:grid-cols-2')}>{items.map(([k, v]) =>
    <div key={k} class="flex justify-between gap-4 py-1.5 border-b border-line"><dt class="text-dim shrink-0">{k}</dt><dd class="text-right min-w-0 [overflow-wrap:anywhere]">{v}</dd></div>)}</dl>

export function Copy({ text }: { text: string }) {
  const [ok, set] = useState(false)
  return <Button small onClick={async () => {
    try { await navigator.clipboard.writeText(text); set(true); setTimeout(() => set(false), 2000) } catch { toast('Select the text and copy it by hand', 'warn') }
  }}><Icon n={ok ? 'ok' : 'copy'} />{ok ? 'Copied' : 'Copy'}</Button>
}

// JSON
export function Json({ text }: { text: string }) {
  let s = text
  try { s = JSON.stringify(JSON.parse(text), null, 2) } catch { return <pre class="code max-h-96">{text || 'Empty'}</pre> }
  const out: ComponentChildren[] = []
  const re = /("(?:\\.|[^"\\])*")(\s*:)?|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g
  let last = 0
  for (const m of s.matchAll(re)) {
    out.push(s.slice(last, m.index), <span class={m[2] ? 'jk' : m[1] ? 'js' : 'jn'}>{m[1] ?? m[0]}</span>, m[2] ?? '')
    last = m.index + m[0].length
  }
  out.push(s.slice(last))
  return <pre class="code max-h-96" tabIndex={0}>{out}</pre>
}

const pretty = (v: unknown) => { if (v === undefined || v === null || v === '') return ''; try { return JSON.stringify(typeof v === 'string' ? JSON.parse(v) : v, null, 2) } catch { return String(v) } }

// Side-by-side line difference using a longest-common-subsequence table.
export function Diff({ before, after, left = 'Before', right = 'After' }: { before: unknown; after: unknown; left?: string; right?: string }) {
  const a = pretty(before).split('\n'), b = pretty(after).split('\n')
  if (a.length * b.length > 4e6) return <div class="grid md:grid-cols-2 gap-3"><div><h3>{left}</h3><Json text={pretty(before)} /></div><div><h3>{right}</h3><Json text={pretty(after)} /></div></div>
  const t = Array.from({ length: a.length + 1 }, () => new Uint16Array(b.length + 1))
  for (let i = a.length - 1; i >= 0; i--) for (let j = b.length - 1; j >= 0; j--) t[i][j] = a[i] === b[j] ? t[i + 1][j + 1] + 1 : Math.max(t[i + 1][j], t[i][j + 1])
  const rows: [string | null, string | null, boolean][] = []
  let i = 0, j = 0
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) rows.push([a[i++], b[j++], false])
    else {
      const l: string[] = [], r: string[] = []
      while ((i < a.length || j < b.length) && !(i < a.length && j < b.length && a[i] === b[j])) (j >= b.length || i < a.length && t[i + 1][j] >= t[i][j + 1]) ? l.push(a[i++]) : r.push(b[j++])
      for (let k = 0; k < Math.max(l.length, r.length); k++) rows.push([l[k] ?? null, r[k] ?? null, true])
    }
  }
  const shown = rows.map((r, n) => r[2] || rows.slice(Math.max(0, n - 3), n + 4).some(x => x[2]))
  const out: ComponentChildren[] = []
  let gap = false
  rows.forEach((r, n) => {
    if (!shown[n]) { if (!gap) out.push(<tr key={n}><td colSpan={2} class="text-dim px-2 py-1 bg-sunken">Unchanged lines hidden</td></tr>); gap = true; return }
    gap = false
    out.push(<tr key={n}>
      <td class={'align-top px-2 whitespace-pre-wrap [overflow-wrap:anywhere] w-1/2 border-r border-line ' + (r[2] && r[0] !== null ? 'del' : '')}>{r[2] && r[0] !== null && <span class="sr-only">Removed: </span>}{r[0]}</td>
      <td class={'align-top px-2 whitespace-pre-wrap [overflow-wrap:anywhere] w-1/2 ' + (r[2] && r[1] !== null ? 'add' : '')}>{r[2] && r[1] !== null && <span class="sr-only">Added: </span>}{r[1]}</td></tr>)
  })
  return <div class="border border-line rounded overflow-auto max-h-[28rem]" tabIndex={0}><table class="w-full font-mono text-[.84rem] leading-relaxed border-collapse table-fixed">
    <thead class="font-sans text-left"><tr class="bg-sunken"><th class="px-2 py-1.5 font-medium">{left}</th><th class="px-2 py-1.5 font-medium">{right}</th></tr></thead><tbody>{out}</tbody></table></div>
}

// Line chart: thin lines, one axis, crosshair, table view. Gaps stay gaps.
export interface Series { name: string; color: string; dash?: boolean; points: (number | null)[] }
export function Chart({ title, times, series, format, height = 170 }: { title: string; times: number[]; series: Series[]; format: (n: number) => string; height?: number }) {
  const [at, setAt] = useState<number | null>(null)
  const [table, setTable] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const [w, setW] = useState(600)
  useEffect(() => { const o = new ResizeObserver(e => setW(Math.max(240, e[0].contentRect.width))); o.observe(box.current!); return () => o.disconnect() }, [])
  const all = series.flatMap(s => s.points).filter((x): x is number => x !== null)
  const rawMax = Math.max(...all, 0)
  const step = 10 ** Math.floor(Math.log10(rawMax || 1))
  const max = rawMax ? Math.ceil(rawMax / step * 2) / 2 * step : 1
  const L = 52, R = 8, T = 8, B = 22, iw = w - L - R, ih = height - T - B
  const t0 = times[0] ?? 0, t1 = times[times.length - 1] ?? 1
  const x = (t: number) => L + (t1 === t0 ? iw / 2 : (t - t0) / (t1 - t0) * iw), y = (v: number) => T + ih - v / max * ih
  const line = (p: (number | null)[]) => { let d = '', pen = false; p.forEach((v, i) => { if (v === null) { pen = false; return } d += (pen ? 'L' : 'M') + x(times[i]).toFixed(1) + ' ' + y(v).toFixed(1); pen = true }); return d }
  const area = (p: (number | null)[]) => { let d = '', run: number[] = []; const end = () => { if (run.length > 1) d += `M${x(times[run[0]])} ${T + ih}` + run.map(i => `L${x(times[i]).toFixed(1)} ${y(p[i]!).toFixed(1)}`).join('') + `L${x(times[run[run.length - 1]])} ${T + ih}Z`; run = [] }; p.forEach((v, i) => v === null ? end() : run.push(i)); end(); return d }
  const move = (px: number) => { const t = t0 + (px - L) / iw * (t1 - t0); let b = 0; times.forEach((v, i) => { if (Math.abs(v - t) < Math.abs(times[b] - t)) b = i }); setAt(b) }
  return <figure class="min-w-0">
    <figcaption class="flex flex-wrap justify-between gap-x-4 gap-y-1 mb-1"><span class="font-medium">{title}</span>
      <span class="flex flex-wrap gap-4 hint items-center">{series.length > 1 && series.map(s => <span key={s.name} class="inline-flex items-center gap-1.5"><svg width="18" height="8" aria-hidden="true"><path d="M0 4h18" stroke={s.color} stroke-width="2.5" stroke-dasharray={s.dash ? '5 3' : undefined} /></svg>{s.name}</span>)}
        <button class="underline underline-offset-2" onClick={() => setTable(v => !v)}>{table ? 'Show chart' : 'Show table'}</button></span></figcaption>
    <div ref={box} class="relative">
      {!all.length ? <p class="hint py-8">No measurements yet. The first ones appear within a few minutes.</p>
        : table ? <div class="overflow-auto max-h-60 border border-line rounded" tabIndex={0}><table class="tbl"><thead><tr><th>Time</th>{series.map(s => <th class="num" key={s.name}>{s.name}</th>)}</tr></thead><tbody>{times.map((t, i) => <tr key={t}><td>{when(t)}</td>{series.map(s => <td class="num" key={s.name}>{s.points[i] === null ? 'no data' : format(s.points[i]!)}</td>)}</tr>).reverse()}</tbody></table></div>
        : <><svg width={w} height={height} role="img" aria-label={title + '. Use Show table for the values.'} class="block" onPointerMove={e => move(e.offsetX)} onPointerLeave={() => setAt(null)}>
          {[0, .5, 1].map(f => <g key={f}><path d={`M${L} ${y(max * f)}H${w - R}`} stroke="var(--line)" /><text x={L - 7} y={y(max * f) + 4} text-anchor="end" font-size="12" fill="var(--dim)">{format(max * f)}</text></g>)}
          <text x={L} y={height - 5} font-size="12" fill="var(--dim)">{when(t0)}</text><text x={w - R} y={height - 5} text-anchor="end" font-size="12" fill="var(--dim)">{when(t1)}</text>
          {series.map((s, k) => !s.dash && <path key={'a' + k} d={area(s.points)} fill={s.color} opacity=".13" />)}
          {series.map(s => <path key={s.name} d={line(s.points)} fill="none" stroke={s.color} stroke-width="2" stroke-linejoin="round" stroke-dasharray={s.dash ? '5 3' : undefined} />)}
          {at !== null && <><path d={`M${x(times[at])} ${T}V${T + ih}`} stroke="var(--line2)" />{series.map(s => s.points[at] !== null && <circle key={s.name} cx={x(times[at])} cy={y(s.points[at]!)} r="4" fill={s.color} stroke="var(--surface)" stroke-width="2" />)}</>}
        </svg>
          {at !== null && <div class="absolute top-1 pointer-events-none panel px-3 py-2 text-[.9rem] shadow-pop" style={x(times[at]) > w / 2 ? `right:${w - x(times[at]) + 10}px` : `left:${x(times[at]) + 10}px`}><div class="text-dim">{when(times[at])}</div>{series.map(s => <div key={s.name} class="whitespace-nowrap">{s.name}: <b class="font-semibold">{s.points[at] === null ? 'no data' : format(s.points[at]!)}</b></div>)}</div>}</>}
    </div>
  </figure>
}

