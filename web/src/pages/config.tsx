import { useEffect, useState } from 'preact/hooks'
import { Any, api, ApiError, can, useApi } from '../lib'
import { Button, Notice, toast } from '../ui'

// useSection edits one policy-wide setting. Saving states which revision was
// seen, so two people can never overwrite each other silently.
export function useSection<T = Any>(key: string, scope?: string) {
  const path = '/config' + (scope ? '?policy=' + encodeURIComponent(scope) : '')
  const q = useApi<Any>(path, ['config'])
  const sec = q.data?.sections[key]
  const [draft, setDraft] = useState<T | null>(null)
  const [base, setBase] = useState(0)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [stale, setStale] = useState(false)
  useEffect(() => {
    if (!sec) return
    if (draft === null) { setDraft(structuredClone(sec.value)); setBase(sec.revision) }
    else if (sec.revision !== base) {
      if (JSON.stringify(draft) === JSON.stringify(sec.value)) setBase(sec.revision)
      else setStale(true)
    }
  }, [sec?.revision])
  const reset = () => { if (sec) { setDraft(structuredClone(sec.value)); setBase(sec.revision); setStale(false); setError('') } }
  const save = async (value: T, message = '', done = 'Saved. The nodes are applying it') => {
    setBusy(true); setError('')
    try {
      await api('POST', path, { base: { [key]: base }, changes: { [key]: value }, message })
      const c = await api('GET', path)
      setDraft(structuredClone(c.sections[key].value)); setBase(c.sections[key].revision); setStale(false)
      void q.reload(); toast(done)
      return true
    } catch (e) { setError((e as Error).message); if (e instanceof ApiError && e.status === 409) setStale(true); return false }
    finally { setBusy(false) }
  }
  const dirty = !!sec && draft !== null && JSON.stringify(draft) !== JSON.stringify(sec.value)
  const overrides = Object.entries<Any>(q.data?.overrides ?? {}).filter(([, v]) => v[key]).map(([k]) => k)
  return { q, value: draft, set: setDraft as (v: T) => void, save, reset, dirty, busy, error, stale, overrides, meta: sec }
}
type Sec = Omit<ReturnType<typeof useSection<Any>>, "set" | "value" | "save"> & { value: Any; set: (v: Any) => void; save: (v: Any, m?: string, d?: string) => Promise<boolean> }

export function SaveBar({ s, message }: { s: Sec; message?: string }) {
  if (!can('operator')) return <p class="hint mt-4">Your account can view these settings but not change them.</p>
  return <div class="mt-4">
    {s.stale && <Notice t="warn" title="Someone else changed this setting" actions={<Button small onClick={s.reset}>Load their version</Button>}>Your edits are still here, but they are based on an older version.</Notice>}
    {s.error && !s.stale && <Notice t="bad" title="Nothing was changed">{s.error}</Notice>}
    <div class="flex flex-wrap gap-2 items-center"><Button kind="primary" busy={s.busy} disabled={!s.dirty || s.stale} onClick={() => void s.save(s.value, message)}>Save for this policy</Button>{s.dirty && <Button onClick={s.reset}>Discard</Button>}{s.dirty && <span class="hint">Unsaved changes</span>}</div>
  </div>
}
export const Overridden = ({ s }: { s: Sec }) => s.overrides.length ? <p class="hint mb-3">{s.overrides.length} node{s.overrides.length > 1 ? 's have their' : ' has its'} own value for this setting. See the node's local settings.</p> : null
