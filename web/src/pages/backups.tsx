import { useState } from 'preact/hooks'
import { Any, api, bytes, can, useApi, when } from '../lib'
import { Button, Check, confirmThen, Data, Dialog, Diff, Empty, Icon, Input, Link, Notice, Page, Problem, Section, Select, State, toast, useAction } from '../ui'

export function Backups() {
  const q = useApi<Any>(can('admin') ? '/backups' : null)
  const [make, setMake] = useState<Any>(null)
  const [res, setRes] = useState<Any>(null)
  const act = useAction()
  if (!can('admin')) return <Page title="Backups"><div class="panel"><Empty>Only administrators can work with backups.</Empty></div></Page>
  return <Page title="Backups" about="A backup holds the cluster's settings and this node's AdGuard Home file. Every backup is read back and checked when it is made." actions={<><label class="btn">Restore from a file<input type="file" class="sr-only" onChange={async e => { const f = e.currentTarget.files?.[0]; e.currentTarget.value = ''; if (!f) return; const b = new Uint8Array(await f.arrayBuffer()); let s = ''; for (let i = 0; i < b.length; i += 32768) s += String.fromCharCode(...b.subarray(i, i + 32768)); setRes({ data: btoa(s), title: f.name, enc: b[0] === 123 }) }} /></label><Button kind="primary" onClick={() => setMake({ passphrase: '', again: '', history: false, enc: false })}>Create backup</Button></>}>
    <Data q={q} skeleton="table">{d => <Section title={'Stored on ' + d.nodeName} flush about={<>Each node keeps its own copies. Download important ones: a backup on a failed disk does not help. <Link to="/settings">Schedule and retention</Link></>}>{d.backups.length ? <table class="tbl"><thead><tr><th>Created</th><th>Kind</th><th>Contents</th><th class="num">Size</th><th></th></tr></thead><tbody>{d.backups.map((b: Any) => <tr key={b.name}><td class="whitespace-nowrap">{when(b.at)}<div class="hint mono">{b.name}</div></td><td>{{ automatic: 'Automatic', manual: 'Manual', update: 'Before an update' }[b.kind as string] ?? b.kind}</td><td>{!b.valid ? <State t="bad">{b.error}</State> : b.encrypted ? <State t="ok">Encrypted, with secrets</State> : <State t="ok">Verified, without secrets. Revision {b.revision}</State>}</td><td class="num">{bytes(b.size)}</td>
      <td class="num whitespace-nowrap"><a class="btn btn-sm" href={'/api/v1/backups/' + b.name} download>Download</a> <Button small disabled={!b.valid} onClick={() => setRes({ name: b.name, title: when(b.at), enc: b.encrypted })}>Restore</Button> <Button small kind="quiet" aria-label={'Delete ' + b.name} onClick={() => confirmThen({ title: 'Delete this backup?', body: b.name, action: 'Delete', danger: true, run: async () => { await api('DELETE', '/backups/' + b.name); await q.reload() } })}><Icon n="trash" /></Button></td></tr>)}</tbody></table> : <Empty>No backups on this node yet. One is made every night, and before each update.</Empty>}</Section>}</Data>
    <Section title="If several nodes are lost"><p class="max-w-[46rem]">When a majority of voters cannot be brought back, one remaining node can rebuild the cluster with its data: stop the service, then run <span class="mono">sudo agcm recover-cluster</span>. It explains the consequences and asks for confirmation. Other nodes lose their access and join again. The recovery guide in the documentation covers this step by step, and the case where every node in this policy is gone.</p></Section>
    {make && <Dialog title="Create backup" onClose={() => setMake(null)} footer={<><Button onClick={() => setMake(null)}>Cancel</Button><Button kind="primary" busy={act.busy} disabled={make.enc && (make.passphrase.length < 10 || make.passphrase !== make.again)} onClick={async () => { if (await act.run(() => api('POST', '/backups', { passphrase: make.enc ? make.passphrase : '', history: make.history }), 'Backup created and verified')) { setMake(null); void q.reload() } }}>Create</Button></>}>
      <Problem text={act.error} /><Check label="Include secrets and encrypt the backup" hint="Adds users, notification passwords and the cluster's keys. Needed to rebuild a cluster after every node in this policy is lost." checked={make.enc} onChange={enc => setMake({ ...make, enc })} />{make.enc && <><Input label="Passphrase" type="password" hint="At least 10 characters. Without it the backup cannot be opened by anyone." value={make.passphrase} onChange={passphrase => setMake({ ...make, passphrase })} autocomplete="new-password" /><Input label="Repeat passphrase" type="password" value={make.again} onChange={again => setMake({ ...make, again })} autocomplete="new-password" /></>}
      <Check label="Include this node's query and event history" hint="Contains the names your devices looked up, and can be large." checked={make.history} onChange={history => setMake({ ...make, history })} /></Dialog>}
    {res && <Restore r={res} close={() => setRes(null)} />}
  </Page>
}

function Restore({ r, close }: { r: Any; close: () => void }) {
  const [pass, setPass] = useState('')
  const [p, setP] = useState<Any>(null)
  const [sel, setSel] = useState<string[]>([])
  const [settings, setSettings] = useState(false)
  const act = useAction()
  const src = r.data ? { data: r.data } : { name: r.name }
  const look = (sourcePolicy?:string) => act.run(async () => { const x = await api('POST', '/backups/restore', { ...src, passphrase: pass, sourcePolicy }); setP(x); setSel(x.differences.map((d: Any) => d.section)) })
  return <Dialog title={'Restore ' + r.title} wide onClose={close} footer={<><Button onClick={close}>Cancel</Button>{!p ? <Button kind="primary" busy={act.busy} disabled={r.enc && !pass} onClick={() => void look()}>Compare with the present state</Button> : <Button kind="primary" busy={act.busy} disabled={!sel.length && !settings} onClick={async () => { if (await act.run(() => api('POST', '/backups/restore', { ...src, passphrase: pass, sections: sel, settings,sourcePolicy:p.sourcePolicy }))) { toast('Restored as a new revision'); close() } }}>Restore on all nodes in this policy</Button>}</>}>
    <Problem text={act.error} />
    {!p ? r.enc ? <Input label="Passphrase" type="password" value={pass} onChange={setPass} autofocus /> : <p>Nothing changes yet. First you see what differs.</p> : <>
      <Select label="Source policy in backup" value={p.sourcePolicy} options={p.policies.map((x:Any)=>[x.id,x.name])} onChange={id=>void look(id)}/><p>Restoring into the currently selected policy. Other policies are not changed.</p><p>From cluster “{p.manifest.cluster}”, node {p.manifest.nodeName}, revision {p.manifest.revision}, {when(p.manifest.createdAt)}.</p>
      {!p.differences.length ? <Notice t="ok" title="The DNS configuration is the same as now" /> : p.differences.map((d: Any) => <div key={d.section}><Check label={d.title} checked={sel.includes(d.section)} onChange={v => setSel(v ? [...sel, d.section] : sel.filter(x => x !== d.section))} /><details class="ml-7 mt-1"><summary>Show difference</summary><div class="mt-1"><Diff before={d.local} after={d.cluster} left="Now" right="After restoring" /></div></details></div>)}
      <Check label="Application settings" hint="Retention, detection, schedules. Notification channels stay as they are now." checked={settings} onChange={setSettings} /></>}
  </Dialog>
}
