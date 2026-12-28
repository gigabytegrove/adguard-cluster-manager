import { Networks, NetworkEditor, newNetwork, linkReady, choices, describe } from './networks'
import { canonicalIPv4CIDR } from './network-address'
import { useState } from 'preact/hooks'
import { Any, api, can, policyID, ms, useApi, go, useLocation, when } from '../lib'
import { Button, Check, confirmThen, Data, Dialog, Empty, Facts, Icon, Input, Link, Missing, Notice, NumberInput, Page, Problem, Section, Select, State, Tabs, toast, useAction } from '../ui'

export function VirtualIPs() {
  const q = useApi<Any>('/vips', ['vip', 'cluster', 'status'], 15000)
  const policies=useApi<Any>('/policies',['config','cluster'])
  const tabs:[string,string][]=[['addresses','Addresses'],['networks','Service networks'],['members','Eligible nodes'],['history','Failover history']]
  const requested=useLocation().query.get('tab')||'addresses'
  const tab=tabs.some(([k])=>k===requested)?requested:'addresses'
  const [e, setE] = useState<Any>(null)
  const [networkEdit, setNetworkEdit] = useState<Any>(null)
  const [created, setCreated] = useState<Any>(null)
  const d = q.data && {...q.data,policies:policies.data?.policies??[{id:'default',name:'Default'}],networks:{...(created ? {[created.id]:created}:{}),...q.data.networks}}
  return <Page title="Virtual IPs" about="DNS addresses that move to another node when their holder fails. Give these addresses to your DHCP server, not the nodes' own."
    actions={can('admin') && q.data?.nodes.some((n: Any) => n.vipCapable) && <Button kind="primary" onClick={() => setE(draft(d,policyID()))}>Add address</Button>}>
    <Tabs tabs={tabs} value={tab} onChange={t=>go('/vips?tab='+t,true)}/>
    <Data q={q} skeleton="table">{d => {
      const name = Object.fromEntries(d.nodes.map((n: Any) => [n.id, n.name])), able = d.nodes.filter((n: Any) => n.vipCapable)
      const vname = Object.fromEntries(d.vips.map((v: Any) => [v.vip.id, v.vip.address.split('/')[0]]))
      return <>
        {tab==='networks'&&<><p class="mb-3"><Link to="/networks">Manage networks and VLAN interfaces independently</Link></p><Networks d={d} reload={q.reload} add={()=>setNetworkEdit(newNetwork(d))}/></>}
        {tab==='addresses'&&<>
        {!d.vips.length && <div class="panel mb-6"><Empty>{able.length ? <>No virtual addresses yet. Add two or more independent service addresses from your network, reserved outside the DHCP pool. Each can move between eligible nodes.</> : <>No node can hold a virtual address. This needs Linux with Keepalived. Clients can still use the nodes' own addresses, for example two of them as first and second DNS server.</>}</Empty></div>}
        {d.vips.map((x: Any) => <Vip key={x.vip.id} x={x} d={{...d,policies:policies.data?.policies??[]}} name={name} edit={() => setE(structuredClone(x.vip))} reload={q.reload} />)} </>}
        {tab==='members'&&<Section title="Which nodes can take part" flush><table class="tbl"><thead><tr><th>Node</th><th>Virtual addresses</th><th>Fixed address</th></tr></thead><tbody>{d.nodes.map((n: Any) => <tr key={n.id}><td class="font-semibold">{n.name}</td><td>{n.vipCapable ? <State t={n.live?.vip.error ? 'bad' : 'ok'}>{n.live?.vip.error || 'Can hold them'}</State> : <State t="off">{n.vipReason || 'Not possible on this node'}</State>}</td><td class="mono">{n.clusterAddr.replace(/:\d+$/, '')}</td></tr>)}</tbody></table></Section>}
        {tab==='history'&&<Section title="Failover history" flush about="“Without answer” is the time in which standby nodes measured no DNS reply on the address."><Missing items={d.events.missing} />{d.events.items.length ? <table class="tbl"><thead><tr><th>Time</th><th>Address</th><th>Event</th><th class="num">Without answer</th></tr></thead><tbody>{d.events.items.slice(0, 100).map((v: Any, i: number) => <tr key={i}><td>{when(v.ts, true)}</td><td class="mono">{vname[v.vip] ?? 'removed'}</td><td>{v.state === 'answering' ? `Answering again, seen from ${name[v.node]}` : `${name[v.node] ?? 'Former node'} ${{ master: 'took over', backup: 'stands by', fault: 'cannot serve', stop: 'stopped' }[v.state as string] ?? v.state}`}</td><td class="num">{v.ms ? ms(v.ms * 1000) : ''}</td></tr>)}</tbody></table> : <Empty>No changes of holder recorded.</Empty>}</Section>}
        {tab==='networks'&&<Section title="Networks"><p class="max-w-[46rem]">A virtual address only works between nodes in the same Layer 2 network, because it is announced with VRRP and ARP or neighbor messages. Add a separate address for each network. Nodes behind a router keep fixed addresses; use those as additional DNS servers, or announce a shared address with your own routing setup as described in the deployment guide. A takeover needs a few seconds, during which clients repeat their request or use their second server.</p></Section>}
      </>
    }}</Data>
    {e && !networkEdit && d && <Edit v={e} set={setE} d={d} addNetwork={()=>setNetworkEdit(newNetwork(d,e.address))} close={() => { setE(null); void q.reload() }} />}
    {networkEdit && d && <NetworkEditor d={d} initial={networkEdit} close={()=>setNetworkEdit(null)} saved={async (n:Any)=>{
      setCreated(n)
      if(e) setE(selectNetwork(e,n,d))
      setNetworkEdit(null)
      await q.reload()
      setCreated(null)
    }}/>}
  </Page>
}

const ifaceOf = (n: Any) => (n.live?.interfaces ?? []).find((i: Any) => i.address === n.clusterAddr.replace(/:\d+$/, ''))
function draft(d: Any,policy='default') {
  const able = d.nodes.filter((n: Any) => n.vipCapable&&(n.policyId||'default')===policy), used = new Set(d.vips.map((v: Any) => v.vip.vrid)), k = d.vips.length % Math.max(1, able.length)
  let vrid = 53; while (used.has(vrid)) vrid++
  const pre = ifaceOf(able[0] ?? {})?.prefix ?? ''
  // The preferred holder differs per address, so load is spread while all nodes are up.
  const order = [...able.slice(k), ...able.slice(0, k)]
  return { id: 'new', policyId:policy, name: 'DNS ' + (d.vips.length + 1), address: pre ? pre.replace(/\d+\/(\d+)$/, '/$1') : '', vrid, members: order.slice(0, 1).map((n: Any) => ({ node: n.id, interface: ifaceOf(n)?.interface ?? '', priority: 0 })), autoMembers: true, preempt: false, preemptDelay: 0, unicast: true, advertMs: 1000, checkSeconds: 2, rise: 3, fall: 2, enabled: true }
}

function selectNetwork(v:Any,n:Any,d:Any) {
  if (!n) return {...v,networkId:'',members:draft(d,v.policyId||'default').members,address:v.address}
  const eligible=d.nodes.filter((x:Any)=>x.vipCapable&&(x.policyId||'default')===(v.policyId||'default')&&n.links[x.id])
  const k=d.vips.filter((x:Any)=>x.vip.id!==v.id&&x.vip.networkId===n.id).length%Math.max(eligible.length,1)
  const order=[...eligible.slice(k),...eligible.slice(0,k)]
  const used=new Set(d.vips.filter((x:Any)=>x.vip.id!==v.id&&x.vip.networkId===n.id).map((x:Any)=>x.vip.vrid))
  let vrid=53;while(used.has(vrid)&&vrid<=255)vrid++;if(vrid>255){vrid=1;while(used.has(vrid)&&vrid<255)vrid++}
  return {...v,networkId:n.id,members:order.map((x:Any)=>({node:x.id,interface:n.links[x.id].interface,priority:0})),
    address:canonicalIPv4CIDR(v.address)===n.cidr?v.address:'',vrid,enabled:v.enabled&&order.length>0&&order.every((x:Any)=>linkReady(x,n,n.links[x.id]))}
}

function Vip({ x, d, name, edit, reload }: Any) {
  const v = x.vip, act = useAction()
  const last = d.events.items.find((e: Any) => e.vip === v.id && e.state === 'master'), gap = d.events.items.find((e: Any) => e.vip === v.id && e.state === 'answering')
  return <Section title={v.address.split('/')[0]} about={[v.name,d.policies?.find((p:Any)=>p.id===(v.policyId||'default'))?.name,describe(d.networks?.[v.networkId])].filter(Boolean).join(" · ")} actions={<>{can('admin') && <><Button small onClick={edit}>Edit</Button><Button small kind="danger" onClick={() => confirmThen({ title: `Delete ${v.address}?`, body: 'Devices that use this address as their only DNS server lose name resolution. Change your DHCP settings first.', action: 'Delete', danger: true, run: async () => { await api('DELETE', '/vips/' + v.id); await reload() } })}>Delete</Button></>}</>}>
    {x.duplicate && <Notice t="bad" title="More than one device answers for this address">Clients may reach the wrong one. Check for a device with the same address, and that VRRP is not blocked between the nodes.</Notice>}
    <Facts items={[['Held by', !v.enabled ? <State t="off">Switched off</State> : x.owners.length ? <State t={x.owners.length > 1 ? 'bad' : 'ok'}>{x.owners.map((o: string) => name[o]).join(' and ')}</State> : <State t="bad">Nobody</State>], ['Last takeover', last ? `${when(last.ts, true)} by ${name[last.node]}` : 'none recorded'], ['Last time without answer', gap ? ms(gap.ms * 1000) : 'none recorded'], ['Returns to preferred node', v.preempt ? v.preemptDelay ? `after ${v.preemptDelay} s` : 'yes, at once' : 'no, stays where it is'], ['Membership', v.autoMembers ? 'Automatic' : 'Manual'], ['Preferred ownership', v.autoMembers && !v.manualPlacement ? 'Automatically distributed' : 'Manual'], ['Router ID', v.vrid], ['Health check', `every ${v.checkSeconds} s, fails after ${v.fall}, recovers after ${v.rise}`]]} />
    <Problem text={act.error} />
    <div class="overflow-x-auto mt-3"><table class="tbl"><thead><tr><th>Order</th><th>Node</th><th>Interface</th><th>Priority</th><th>State</th><th></th></tr></thead><tbody>{v.members.map((m: Any, i: number) => {
      const n = d.nodes.find((y: Any) => y.id === m.node), own = x.owners.includes(m.node), network=d.networks?.[v.networkId], ready=!network||linkReady(n,network,network.links[m.node]), policyReady = !n?.policyId || (n.applied?.status === "applied" && n.applied.revision > 0 && (n.applied.policyId || "default") === (v.policyId || "default")), ok = n?.online && n.live.agh.dnsOk && !n.maintenance && ready && policyReady
      return <tr key={m.node}><td>{i + 1}</td><td class="font-semibold">{name[m.node]}</td><td class="mono">{m.interface}</td><td>{m.priority}</td><td>{own ? <State t="ok">Holds the address</State> : m.activateAfter > Date.now() ? <State t="wait">Joining</State> : !n?.online ? <State t="bad">Offline</State> : n.maintenance ? <State t="off">In maintenance</State> : !ready ? <State t="bad">Service interface unavailable</State> : !n.live.agh.dnsOk ? <State t="bad">DNS check fails</State> : !policyReady ? <State t="wait">Applying DNS policy</State> : <State t="ok">Ready to take over</State>}</td>
        <td class="num">{can('operator') && !own && v.enabled && <Button small disabled={!ok || act.busy} busy={act.busy} onClick={() => void act.run(async () => { const r = await api('POST', `/vips/${v.id}/failover`, { node: m.node }); toast(`Moved in ${(r.ms / 1000).toFixed(1)} s`); await reload() })}>Move here</Button>}</td></tr> })}</tbody></table></div>
  </Section>
}

function Edit({ v, set, d, close, addNetwork }: Any) {
  const act = useAction(), S = (p: Any) => set({ ...v, ...p }), able = d.nodes.filter((n: Any) => n.vipCapable&&(n.policyId||'default')===(v.policyId||'default'))
  const network=d.networks?.[v.networkId]
  const out = able.filter((n: Any) => (!network||network.links[n.id])&& !v.members.some((m: Any) => m.node === n.id))
  const move = (i: number, k: number) => { const l = [...v.members]; [l[i], l[i + k]] = [l[i + k], l[i]]; S({ members: l, manualPlacement: true }) }
  return <Dialog title={v.id === 'new' ? 'Add virtual address' : 'Edit ' + v.address} wide onClose={close} footer={<><Button onClick={close}>Cancel</Button><Button kind="primary" busy={act.busy} onClick={async () => { if (await act.run(() => api('PUT', '/vips/' + v.id, v), 'Saved. The nodes are applying it')) close() }}>Save</Button></>}>
    <Problem text={act.error} />
    <div class="grid gap-2">
      <Select label="DNS policy" hint="Only nodes assigned to this policy can hold this address. To change an existing address’s policy, retire it before creating its replacement." disabled={v.id!=='new'} value={v.policyId||'default'} options={d.policies.map((p:Any)=>[p.id,p.name])} onChange={id=>{const next={...v,policyId:id,members:draft(d,id).members};set(selectNetwork(next,network,d))}}/>
      <Select label="Service network" value={v.networkId||''} options={[[ '', 'Cluster / existing configuration' ],...choices(d.networks)]} onChange={id=>set(selectNetwork(v,d.networks?.[id],d))}/>
      <div><Button small onClick={addNetwork}>Add service network</Button></div>
      {network && <Notice t={network.enabled?'ok':'warn'} title={describe(network)}>{!network.enabled?'Network is disabled. Enable it in Service networks before activating the VIP.':'VIPs use the fixed service addresses and interfaces shown below, not the cluster management network.'}</Notice>}
    </div>
    <div class="grid sm:grid-cols-2 gap-4"><Input label="Address" mono hint="With the prefix length of the network. It must be free and outside the DHCP range." placeholder="Address/prefix" value={v.address} onChange={address => {
      const match=Object.values(d.networks??{}).find((n:Any)=>canonicalIPv4CIDR(address)===n.cidr)
      if(!v.networkId&&match&&v.id==='new')set(selectNetwork({...v,address},match,d))
      else S({address})
    }} autofocus /><Input label="Name" value={v.name} onChange={name => S({ name })} /></div>
    {!network && canonicalIPv4CIDR(v.address) && !able.some((n:Any)=>canonicalIPv4CIDR(ifaceOf(n)?.prefix||'')===canonicalIPv4CIDR(v.address)) &&
      <Notice t="warn" title="This address belongs to another subnet">Create or select its service network and configure each node's tagged or existing interface. The management interface cannot announce this address on another VLAN. <Button small onClick={addNetwork}>Configure service network</Button></Notice>}
    {network && <div class="overflow-x-auto"><table class="tbl"><thead><tr><th>Node</th><th>Fixed service address</th><th>Interface</th><th>Status</th></tr></thead><tbody>{v.members.map((m:Any)=>{
      const n=d.nodes.find((x:Any)=>x.id===m.node),b=network.links[m.node]
      return <tr key={m.node}><td>{n?.name}</td><td class="mono">{b?.address}</td><td class="mono">{b?.interface}</td><td><State t={b&&linkReady(n,network,b)?'ok':'wait'}>{b&&linkReady(n,network,b)?'Address ready':'Not ready'}</State>{n?.live?.vip?.networkErrors?.[network.id]&&<p class="hint text-err">{n.live.vip.networkErrors[network.id]}</p>}</td></tr>
    })}</tbody></table></div>}
    <Check label="Automatically include nodes in this policy" hint="Include healthy nodes using this policy on this same Layer 2 subnet, including future members. Turn off to manage a restricted member list manually." checked={!!v.autoMembers} onChange={autoMembers => S({ autoMembers })} />
    {v.autoMembers && <Check label="Automatically distribute preferred owners" hint="Spread virtual addresses across healthy members, with delayed return to the preferred owner. Turn off to keep an explicit order. Failover remains enabled either way." checked={!v.manualPlacement} onChange={x => S({ manualPlacement: !x })} />}
    <div><h3 class="mb-1">Nodes in order of preference</h3><table class="tbl"><tbody>{v.members.map((m: Any, i: number) => { const n = d.nodes.find((x: Any) => x.id === m.node), ifs = [...new Set<string>((n?.live?.interfaces ?? []).map((x: Any) => x.interface))]; if (m.interface && !ifs.includes(m.interface)) ifs.push(m.interface); return <tr key={m.node}><td class="w-8">{i + 1}</td><td class="font-semibold">{n?.name}</td><td><select disabled={!!network} class="input !w-40" aria-label={'Interface of ' + n?.name} value={m.interface} onChange={e => S({ members: v.members.map((y: Any, k: number) => k === i ? { ...y, interface: e.currentTarget.value } : y) })}>{ifs.map(x => <option key={x}>{x}</option>)}</select></td><td class="num whitespace-nowrap"><Button small kind="quiet" aria-label="Move up" disabled={!i} onClick={() => move(i, -1)}><Icon n="up" /></Button><Button small kind="quiet" aria-label="Move down" disabled={i === v.members.length - 1} onClick={() => move(i, 1)}><Icon n="down" /></Button><Button small kind="quiet" aria-label={'Remove ' + n?.name} disabled={!!v.autoMembers} onClick={() => S({ members: v.members.filter((_: Any, k: number) => k !== i) })}><Icon n="trash" /></Button></td></tr> })}</tbody></table>
      {out.length > 0 && <div class="flex flex-wrap gap-2 mt-2">{out.map((n: Any) => <Button small key={n.id} onClick={() => S({ members: [...v.members, { node: n.id, interface: network?.links[n.id]?.interface ?? ifaceOf(n)?.interface ?? '', priority: 0 }] })}><Icon n="plus" />{n.name}</Button>)}</div>}</div>
    <div class="grid sm:grid-cols-2 gap-4"><Check label="In use" checked={v.enabled} onChange={enabled => S({ enabled })} /><Check label="Return to the preferred node when it recovers" hint="Off avoids a second interruption after each failure." disabled={!!v.autoMembers && !v.manualPlacement} checked={v.preempt} onChange={preempt => S({ preempt })} /></div>
    <details><summary class="font-medium">Timing and protocol</summary><div class="grid sm:grid-cols-3 gap-4 mt-3"><NumberInput label="Router ID" hint="Unique in this network, 1 to 255" min={1} max={255} value={v.vrid} onChange={vrid => S({ vrid })} /><NumberInput label="Announce every (ms)" min={100} max={10000} value={v.advertMs} onChange={advertMs => S({ advertMs })} /><NumberInput label="Check DNS every (s)" min={1} max={60} value={v.checkSeconds} onChange={checkSeconds => S({ checkSeconds })} /><NumberInput label="Failures before moving" min={1} max={20} value={v.fall} onChange={fall => S({ fall })} /><NumberInput label="Successes before returning" min={1} max={20} value={v.rise} onChange={rise => S({ rise })} />{v.preempt && <NumberInput label="Wait before returning (s)" min={0} max={1000} value={v.preemptDelay} onChange={preemptDelay => S({ preemptDelay })} />}</div><p class="mt-3"><Check label="Talk to the other nodes directly" hint="Unicast VRRP. Works with switches that filter multicast. Turn off only if you need standard multicast VRRP." checked={v.unicast} onChange={unicast => S({ unicast })} /></p></details>
  </Dialog>
}

