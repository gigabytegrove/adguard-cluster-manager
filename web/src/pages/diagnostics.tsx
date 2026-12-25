import { useState } from 'preact/hooks'
import { Any, api, can, ms, plural, useApi, when } from '../lib'
import { Button, Check, Empty, Input, Notice, Page, Problem, Section, Select, State, Tone, useAction } from '../ui'

const tones: Record<string, [Tone, string]> = { pass: ['ok', 'Passed'], warn: ['warn', 'Attention'], fail: ['bad', 'Failed'], skip: ['off', 'Not checked'] }

export function Diagnostics() {
  const nodes = useApi<Any[]>('/nodes'), vips = useApi<Any>('/vips')
  const [r, setR] = useState<Any>(null)
  const [f, set] = useState({ node: '', name: 'example.com', type: 'A', net: 'udp', target: 'adguard', dnssec: false })
  const [ans, setAns] = useState<Any[] | null>(null)
  const run = useAction(), look = useAction()
  const all = r?.nodes.flatMap((n: Any) => n.data ?? []) ?? [], bad = all.filter((c: Any) => c.status === 'fail').length + (r?.nodes.filter((n: Any) => !n.ok).length ?? 0)
  const groups = [...new Set<string>(all.map((c: Any) => c.group))]
  if (!can('operator')) return <Page title="Diagnostics"><div class="panel"><Empty>Operators and administrators can run diagnostics.</Empty></div></Page>
  return <Page title="Diagnostics" actions={<>{can('admin') && <a class="btn" href="/api/v1/diagnostics/bundle" download>Download diagnostic bundle</a>}<Button kind="primary" busy={run.busy} onClick={() => void run.run(async () => setR(await api('POST', '/diagnostics/run', {})))}>{run.busy ? 'Checking every node…' : 'Check every node'}</Button></>}>
    <Problem text={run.error} />
    {r && <><Notice t={bad ? 'bad' : 'ok'} title={bad ? `${plural(bad, 'check')} failed` : 'Every check that could run has passed'}>Finished at {when(r.at, true)}.</Notice>
      <Section title="Results" flush><table class="tbl"><thead><tr><th>Check</th>{r.nodes.map((n: Any) => <th key={n.node}>{n.name}</th>)}</tr></thead><tbody>{r.nodes.some((n: Any) => !n.ok) && <tr><td>Node answers</td>{r.nodes.map((n: Any) => <td key={n.node}>{n.ok ? <State t="ok">Yes</State> : <State t="bad">{n.error}</State>}</td>)}</tr>}
        {groups.flatMap(g => [<tr key={g}><td colSpan={r.nodes.length + 1} class="bg-sunken font-semibold">{g}</td></tr>, ...[...new Set<string>(all.filter((c: Any) => c.group === g).map((c: Any) => c.name))].map(k => <tr key={g + k}><td>{k}</td>{r.nodes.map((n: Any) => { const c = n.data?.find((x: Any) => x.group === g && x.name === k); return <td key={n.node}>{c ? <><State t={tones[c.status][0]}>{tones[c.status][1]}</State><div class="hint [overflow-wrap:anywhere]">{c.detail}</div></> : ''}</td> })}</tr>)])}</tbody></table></Section></>}
    {!r && !run.busy && <div class="panel mb-6"><Empty>The check tests DNS over UDP and TCP, recursion, DNSSEC, virtual addresses, connections between nodes, certificates, ports, clocks and configuration on every node. It changes nothing.</Empty></div>}
    <Section title="Look up a name" about="Ask one or all nodes directly, to compare their answers."><form class="grid sm:grid-cols-2 lg:grid-cols-6 gap-4 items-end" onSubmit={e => { e.preventDefault(); void look.run(async () => setAns(await api('POST', '/diagnostics/lookup', f))) }}>
      <div class="lg:col-span-2"><Input label="Name" mono required value={f.name} onChange={name => set({ ...f, name })} /></div><Select label="Type" value={f.type} onChange={type => set({ ...f, type })} options={['A', 'AAAA', 'CNAME', 'MX', 'NS', 'TXT', 'SOA', 'SRV', 'PTR', 'CAA', 'DS', 'DNSKEY', 'HTTPS'].map(t => [t, t])} /><Select label="Over" value={f.net} onChange={net => set({ ...f, net })} options={[['udp', 'UDP'], ['tcp', 'TCP']]} />
      <Select label="Ask" value={f.target} onChange={target => set({ ...f, target })} options={[['adguard', 'AdGuard Home'], ['resolver', 'Recursive resolver'], ...(vips.data?.vips ?? []).map((v: Any) => [v.vip.id, 'Virtual ' + v.vip.address.split('/')[0]] as [string, string])]} /><Select label="From" value={f.node} onChange={node => set({ ...f, node })} options={[['', 'Every node'], ...(nodes.data ?? []).map(n => [n.id, n.name] as [string, string])]} />
      <Check label="Show signatures" checked={f.dnssec} onChange={dnssec => set({ ...f, dnssec })} /><div><Button type="submit" kind="primary" busy={look.busy}>Look up</Button></div></form><Problem text={look.error} />
      {ans && <table class="tbl mt-4"><thead><tr><th>Node</th><th>Result</th><th>Answer</th><th class="num">Time</th></tr></thead><tbody>{ans.map(a => <tr key={a.node}><td class="font-semibold">{a.name}</td><td>{!a.ok ? <State t="bad">{a.error}</State> : a.data.error ? <State t="bad">{a.data.error}</State> : <><State t={a.data.ok ? 'ok' : 'warn'}>{a.data.rcode}</State>{a.data.authenticated && <div class="hint">DNSSEC validated</div>}</>}</td><td class="mono">{a.data?.answers?.map((x: string) => <div key={x}>{x}</div>)}</td><td class="num">{a.ok ? ms(a.data.us) : ''}</td></tr>)}</tbody></table>}</Section>
  </Page>
}
