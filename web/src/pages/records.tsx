import { useState } from 'preact/hooks'
import { Any, can, go, useLocation } from '../lib'
import { Button, Check, confirmThen, Data, Dialog, Empty, Icon, Input, NumberInput, Page, Problem, Section, Select, State, Tabs } from '../ui'
import { Overridden, useSection } from './config'

export function Records() {
  const tab = useLocation().query.get('tab') ?? 'rewrites'
  return <Page title="DNS records" about="Names that the cluster answers itself, the same on every node in this policy.">
    <Tabs value={tab} onChange={t => go('/records?tab=' + t, true)} tabs={[['rewrites', 'Rewrites'], ['records', 'Other record types']]} />
    {tab === 'rewrites' ? <Rewrites /> : <Local />}
  </Page>
}

function Rewrites() {
  const s = useSection('rewrites')
  const [e, setE] = useState<Any>(null)
  const [find, setFind] = useState('')
  const op = can('operator')
  const put = async () => {
    const items = [...s.value.items], n = { domain: e.domain.trim(), answer: e.answer.trim(), enabled: e.enabled }
    if (e.i === undefined) items.push(n); else items[e.i] = n
    if (await s.save({ ...s.value, items }, e.i === undefined ? `Added rewrite for ${n.domain}` : `Changed rewrite for ${n.domain}`)) setE(null)
  }
  return <Data q={s.q}>{() => s.value && <>
    <Overridden s={s} />{!e && <Problem text={s.error} />}
    <Section title="Rewrites" flush about="Address and alias records, handled by AdGuard Home. Use *.example.lan to match every name below a domain." actions={<><input class="input !w-52" type="search" placeholder="Search" aria-label="Search rewrites" value={find} onInput={x => setFind(x.currentTarget.value)} />{op && <Button kind="primary" onClick={() => setE({ domain: '', answer: '', enabled: true })}>Add rewrite</Button>}</>}>
      {!s.value.enabled && <p class="px-4 py-2 border-b border-line"><State t="warn">All rewrites are switched off</State></p>}
      {s.value.items.length ? <table class="tbl"><thead><tr><th>Domain</th><th>Answer</th><th>State</th><th></th></tr></thead><tbody>{s.value.items.map((r: Any, i: number) => (r.domain + r.answer).includes(find.toLowerCase()) && <tr key={r.domain + r.answer}><td class="mono">{r.domain}</td><td class="mono">{r.answer}</td><td><State t={r.enabled ? 'ok' : 'off'}>{r.enabled ? 'On' : 'Off'}</State></td><td class="num whitespace-nowrap">{op && <><Button small kind="quiet" onClick={() => setE({ ...r, i })} aria-label={'Edit ' + r.domain}><Icon n="edit" /></Button><Button small kind="quiet" aria-label={'Delete ' + r.domain} onClick={() => confirmThen({ title: `Delete ${r.domain}?`, body: `Devices will no longer receive ${r.answer} for this name.`, action: 'Delete', danger: true, run: async () => { if (!await s.save({ ...s.value, items: s.value.items.filter((_: Any, k: number) => k !== i) }, `Deleted rewrite for ${r.domain}`, 'Deleted')) throw new Error('Reload the page and try again. Someone else may have changed the list.') } })}><Icon n="trash" /></Button></>}</td></tr>)}</tbody></table>
        : <Empty>No rewrites yet. Add one to give a device a name, for example nas.lan with the answer 192.168.0.10.</Empty>}
    </Section>
    {op && <Check label="Answer rewrites" hint="Turn this off to suspend all rewrites without deleting them." checked={s.value.enabled} disabled={s.busy} onChange={v => void s.save({ ...s.value, enabled: v }, v ? 'Rewrites switched on' : 'Rewrites switched off')} />}
    {e && <Dialog title={e.i === undefined ? 'Add rewrite' : 'Edit rewrite'} onClose={() => setE(null)} footer={<><Button onClick={() => setE(null)}>Cancel</Button><Button kind="primary" busy={s.busy} disabled={!e.domain || !e.answer} onClick={() => void put()}>Save for this policy</Button></>}>
      <Problem text={s.error} /><Input label="Domain" mono value={e.domain} onChange={domain => setE({ ...e, domain })} placeholder="nas.lan" autofocus /><Input label="Answer" mono hint="An IPv4 address, an IPv6 address, or another domain name. Enter A or AAAA to keep the normal answer for that record type." value={e.answer} onChange={answer => setE({ ...e, answer })} placeholder="192.168.0.10" /><Check label="Active" checked={e.enabled} onChange={enabled => setE({ ...e, enabled })} /></Dialog>}
  </>}</Data>
}

const types = ['TXT', 'MX', 'SRV', 'PTR', 'CAA', 'A', 'AAAA', 'HTTPS', 'SVCB', 'NAPTR', 'SSHFP', 'TLSA']
const samples: Record<string, string> = { TXT: '"v=spf1 -all"', MX: '10 mail.home.arpa.', SRV: '0 5 8123 ha.home.arpa.', PTR: 'nas.home.arpa.', CAA: '0 issue "letsencrypt.org"', A: '192.168.0.10', AAAA: 'fd00::10' }

function Local() {
  const s = useSection('resolver')
  const [e, setE] = useState<Any>(null)
  const op = can('operator')
  const save = async (l: Any[], m: string) => s.save({ ...s.value, localRecords: l }, m)
  return <Data q={s.q}>{() => s.value && <>{!e && <Problem text={s.error} />}
    <Section title="Other record types" flush about="Mail, service, text and reverse records, answered by the managed resolver. They only work where AdGuard Home uses that resolver." actions={op && <Button kind="primary" onClick={() => setE({ name: '', type: 'TXT', ttl: 300, value: '' })}>Add record</Button>}>
      {s.value.localRecords.length ? <table class="tbl"><thead><tr><th>Name</th><th>Type</th><th>Value</th><th class="num">TTL</th><th></th></tr></thead><tbody>{s.value.localRecords.map((r: Any, i: number) => <tr key={i}><td class="mono">{r.name}</td><td>{r.type}</td><td class="mono">{r.value}</td><td class="num">{r.ttl} s</td><td class="num whitespace-nowrap">{op && <><Button small kind="quiet" aria-label={'Edit ' + r.name} onClick={() => setE({ ...r, i })}><Icon n="edit" /></Button><Button small kind="quiet" aria-label={'Delete ' + r.name} onClick={() => confirmThen({ title: `Delete this ${r.type} record?`, body: r.name, action: 'Delete', danger: true, run: async () => { if (!await save(s.value.localRecords.filter((_: Any, k: number) => k !== i), `Deleted ${r.type} record ${r.name}`)) throw new Error('Reload the page and try again.') } })}><Icon n="trash" /></Button></>}</td></tr>)}</tbody></table> : <Empty>No records yet. For ordinary names and addresses, use a rewrite instead.</Empty>}
    </Section>
    {e && <Dialog title={e.i === undefined ? 'Add record' : 'Edit record'} onClose={() => setE(null)} footer={<><Button onClick={() => setE(null)}>Cancel</Button><Button kind="primary" busy={s.busy} disabled={!e.name || !e.value} onClick={async () => { const l = [...s.value.localRecords], { i, ...r } = e; if (i === undefined) l.push(r); else l[i] = r; if (await save(l, `Saved ${r.type} record ${r.name}`)) setE(null) }}>Save for this policy</Button></>}>
      <Problem text={s.error} /><Input label="Name" mono value={e.name} onChange={name => setE({ ...e, name })} placeholder="_http._tcp.home.arpa" autofocus /><div class="grid grid-cols-2 gap-4"><Select label="Type" value={e.type} onChange={type => setE({ ...e, type })} options={types.map(t => [t, t])} /><NumberInput label="TTL in seconds" value={e.ttl} min={1} onChange={ttl => setE({ ...e, ttl })} /></div><Input label="Value" mono value={e.value} hint={samples[e.type] ? 'For example ' + samples[e.type] : undefined} onChange={value => setE({ ...e, value })} /></Dialog>}
  </>}</Data>
}
