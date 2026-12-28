import { useCallback, useEffect, useRef, useState } from 'preact/hooks'

export type Any = any // server payloads; shapes are documented in docs/API.md

export class ApiError extends Error {
  constructor(public status: number, message: string) { super(message) }
}

let activePolicy='default'
try { activePolicy=sessionStorage.getItem('agcm-policy')||'default' } catch {}
export const policyID=()=>activePolicy
export const selectPolicy=(id:string,path?:string)=>{
  try{sessionStorage.setItem('agcm-policy',id)}catch{}
  activePolicy=id
  // A full navigation discards old drafts and in-flight reads, preventing
  // settings for one policy from being saved under another policy selection.
  if(path) location.assign(path);else location.reload()
}
let csrf = ''
export const setCsrf = (v: string) => { csrf = v }
let onUnauthorized = () => {}
export const setUnauthorized = (f: () => void) => { onUnauthorized = f }

export async function api<T = Any>(method: string, path: string, body?: unknown, headers: Record<string, string> = {}, signal?: AbortSignal): Promise<T> {
  let r: Response
  try {
    r = await fetch('/api/v1' + path, {
      method, signal, credentials: 'same-origin',
      headers: { 'X-AGCM-Policy':activePolicy, ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}), ...(method !== 'GET' ? { 'X-CSRF-Token': csrf } : {}), ...headers },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch (e) {
    if ((e as Error).name === 'AbortError') throw e
    throw new ApiError(0, 'This node does not answer. Its DNS service may still be working.')
  }
  const text = await r.text()
  let data: Any = null
  try { data = text ? JSON.parse(text) : null } catch { /* handled below */ }
  if (!r.ok) {
    if (r.status === 401 && !path.startsWith('/auth/login') && !path.startsWith('/setup')) onUnauthorized()
    throw new ApiError(r.status, data?.error || `The server answered ${r.status}`)
  }
  return data as T
}

// Live topics pushed by the server refresh the data that depends on them.
type Listener = (topic: string, data: Any) => void
const listeners = new Set<Listener>()
let source: EventSource | null = null
let linked = false
let liveEnabled = false
let reconnectTimer: number | undefined
let heartbeatTimer: number | undefined
let heartbeatBusy = false
let liveGeneration = 0
let reconnectDelay = 1000
const linkListeners = new Set<(v: boolean) => void>()
const setLinked = (v: boolean) => { if (linked !== v) { linked = v; linkListeners.forEach(f => f(v)) } }

function refreshLiveData() {
  listeners.forEach(f => f('__reconnected', null))
}

function markConnected() {
  const recovered = !linked
  reconnectDelay = 1000
  setLinked(true)
  if (recovered) refreshLiveData()
}

function connectLive() {
  if (!liveEnabled || source) return
  const stream = new EventSource('/api/v1/events/stream')
  source = stream
  stream.onopen = () => {
    if (source === stream && liveEnabled) markConnected()
  }
  stream.onerror = () => {
    if (source !== stream || !liveEnabled) return
    setLinked(false)
    stream.close()
    source = null
    if (reconnectTimer !== undefined) return
    reconnectTimer = window.setTimeout(() => {
      reconnectTimer = undefined
      connectLive()
    }, reconnectDelay)
    reconnectDelay = Math.min(reconnectDelay * 2, 10000)
  }
  stream.onmessage = m => {
    if (source !== stream || !liveEnabled) return
    try {
      const d = JSON.parse(m.data)
      listeners.forEach(f => f(d.topic, d.data))
    } catch {
      // A malformed event must not interrupt subsequent events.
    }
  }
}

async function heartbeat() {
  if (!liveEnabled || heartbeatBusy) return
  heartbeatBusy = true
  const generation = liveGeneration
  const controller = new AbortController()
  const timeout = window.setTimeout(() => controller.abort(), 5000)
  try {
    const result = await api<Any>('GET', '/auth/me', undefined, {}, controller.signal)
    if (!liveEnabled || generation !== liveGeneration) return
    if (!result || typeof result.csrf !== 'string') {
      throw new Error('Invalid management response')
    }
    setCsrf(result.csrf)
    if (source?.readyState === EventSource.OPEN) markConnected()
    else connectLive()
  } catch {
    if (liveEnabled && generation === liveGeneration) setLinked(false)
  } finally {
    clearTimeout(timeout)
    if (generation === liveGeneration) heartbeatBusy = false
  }
}

export function startLive() {
  if (liveEnabled) return
  liveEnabled = true
  liveGeneration++
  connectLive()
  heartbeatTimer = window.setInterval(() => void heartbeat(), 5000)
  void heartbeat()
}

export function stopLive() {
  liveEnabled = false
  liveGeneration++
  source?.close()
  source = null
  if (reconnectTimer !== undefined) clearTimeout(reconnectTimer)
  if (heartbeatTimer !== undefined) clearInterval(heartbeatTimer)
  reconnectTimer = undefined
  heartbeatTimer = undefined
  heartbeatBusy = false
  reconnectDelay = 1000
  setLinked(false)
}
export function useLinked() {
  const [v, set] = useState(linked)
  useEffect(() => { linkListeners.add(set); set(linked); return () => { linkListeners.delete(set) } }, [])
  return v
}
export function useTopic(f: Listener) {
  const r = useRef(f)
  r.current = f
  useEffect(() => { const l: Listener = (t, d) => r.current(t, d); listeners.add(l); return () => { listeners.delete(l) } }, [])
}

export interface Loaded<T> { data: T | null; error: string; loading: boolean; at: number; reload: () => Promise<void> }

// useApi keeps the last good data while refreshing, and reports when it is old.
export function useApi<T = Any>(path: string | null, topics: string[] = [], every = 0): Loaded<T> {
  const [s, set] = useState<{ data: T | null; error: string; loading: boolean; at: number; path: string | null }>({ data: null, error: '', loading: true, at: 0, path })
  const seq = useRef(0)
  const load = useCallback(async () => {
    if (!path) return
    const n = ++seq.current
    try {
      const data = await api<T>('GET', path)
      if (n === seq.current) set({ data, error: '', loading: false, at: Date.now(), path })
    } catch (e) {
      if (n === seq.current) set(o => ({ ...o, data: o.path === path ? o.data : null, error: (e as Error).message, loading: false, path }))
    }
  }, [path])
  useEffect(() => {
    set(o => o.path === path ? o : { data: null, error: '', loading: true, at: 0, path })
    void load()
    if (!every) return
    const t = setInterval(() => { if (!document.hidden) void load() }, every)
    return () => clearInterval(t)
  }, [load, every])
  const timer = useRef<number | undefined>(undefined)
  useTopic(t => {
    if ((t !== '__reconnected' && !topics.includes(t)) || timer.current) return
    timer.current = window.setTimeout(() => { timer.current = undefined; void load() }, 700) as unknown as number
  })
  useEffect(() => () => {
    if (timer.current !== undefined) clearTimeout(timer.current)
    seq.current++
  }, [load])
  return { ...s, reload: load }
}

// Navigation
const navListeners = new Set<() => void>()
export function go(to: string, replace = false) {
  history[replace ? 'replaceState' : 'pushState'](null, '', to)
  navListeners.forEach(f => f())
  if (!replace) { window.scrollTo(0, 0); document.getElementById('main')?.focus({ preventScroll: true }) }
}
export function useLocation() {
  const [, tick] = useState(0)
  useEffect(() => {
    const f = () => tick(n => n + 1)
    navListeners.add(f); addEventListener('popstate', f)
    return () => { navListeners.delete(f); removeEventListener('popstate', f) }
  }, [])
  return { path: location.pathname, query: new URLSearchParams(location.search) }
}

// Formatting
export const num = (n: number) => n.toLocaleString(undefined, { maximumFractionDigits: 0 })
export const pct = (a: number, b: number) => b > 0 ? (100 * a / b).toFixed(1) + '%' : '0%'
export function bytes(n: number) {
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < 4) { n /= 1024; i++ }
  return n.toFixed(i && n < 100 ? 1 : 0) + ' ' + u[i]
}
export const ms = (us: number) => us < 100 ? 'under 0.1 ms' : us < 1e6 ? (us / 1000).toFixed(us < 10000 ? 1 : 0) + ' ms' : (us / 1e6).toFixed(1) + ' s'
export function ago(t: number | string) {
  const d = (Date.now() - new Date(t).getTime()) / 1000
  if (d < 5) return 'just now'
  if (d < 60) return Math.floor(d) + ' s ago'
  if (d < 3600) return Math.floor(d / 60) + ' min ago'
  if (d < 86400) return Math.floor(d / 3600) + ' h ago'
  return Math.floor(d / 86400) + ' d ago'
}
export function span(s: number) {
  if (s < 60) return Math.floor(s) + ' s'
  if (s < 3600) return Math.floor(s / 60) + ' min'
  if (s < 86400) return Math.floor(s / 3600) + ' h ' + Math.floor(s % 3600 / 60) + ' min'
  return Math.floor(s / 86400) + ' d ' + Math.floor(s % 86400 / 3600) + ' h'
}
const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString()
export function when(t: number | string, seconds = false) {
  const d = new Date(t)
  const time = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', ...(seconds ? { second: '2-digit' } : {}) })
  return sameDay(d, new Date()) ? time : d.toLocaleDateString(undefined, { day: 'numeric', month: 'short', ...(d.getFullYear() !== new Date().getFullYear() ? { year: 'numeric' } : {}) }) + ' ' + time
}
export const lines = (s: string) => s.split('\n').map(x => x.trim()).filter(Boolean)
export const plural = (n: number, one: string, many = one + 's') => `${num(n)} ${n === 1 ? one : many}`

export function saveFile(name: string, data: Blob) {
  const a = document.createElement('a')
  a.href = URL.createObjectURL(data)
  a.download = name
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 10000)
}

// Session
export interface Me { user: string; role: string; mfa: boolean; recovery: number; self: string; version: string; product: string; session: string }
let me: Me | null = null
export const setMe = (m: Me | null) => { me = m }
export const getMe = () => me!
const rank: Record<string, number> = { viewer: 1, operator: 2, admin: 3 }
export const can = (role: 'viewer' | 'operator' | 'admin') => !!me && rank[me.role] >= rank[role]
