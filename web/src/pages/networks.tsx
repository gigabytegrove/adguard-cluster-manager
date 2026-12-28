import { useState } from 'preact/hooks'
import { Any, api, can, useApi } from '../lib'
import { Button, Check, confirmThen, Data, Dialog, Empty, Input, Link, Notice, NumberInput, Page, Problem, Section, Select, State, useAction } from '../ui'

import { canonicalIPv4CIDR, containsIPv4 } from './network-address'

export const describe = (n: Any) => n ? [n.name, n.vlan ? 'VLAN ' + n.vlan : '', n.cidr].filter(Boolean).join(' · ') : ''
export const choices = (networks: Any): [string,string][] => Object.values(networks ?? {}).map((n: Any) => [n.id, describe(n)])
export const newNetwork = (d: Any, address = '', nodeId = '', parent = '') => {
  const cidr = canonicalIPv4CIDR(address)
  const links = Object.fromEntries(d.nodes.filter((n: Any) => n.vipCapable).map((n: Any) => {
    const existing = (n.live?.interfaces ?? []).find((i: Any) => i.up && canonicalIPv4CIDR(i.prefix || '') === cidr && !!cidr && !(d.vips ?? []).some((v: Any) => v.vip.address.split('/')[0] === i.address) && i.address !== address.split('/')[0])
    const mgmt = (n.live?.interfaces ?? []).find((i: Any) => i.address === n.clusterAddr.replace(/:\d+$/, ''))
    return [n.id, existing ? {mode:'existing',address:existing.address,interface:existing.interface,parent:''} : {mode:'static',address:'',interface:'',parent:mgmt?.interface || ''}]
  }))
  return {id:'new',name:'',description:'',vlan:0,cidr,enabled:!!nodeId,links:nodeId ? {[nodeId]:{mode:'static',address:'',interface:'',parent}} : address ? links : {}}
}

export const linkReady = (n: Any, network: Any, b: Any) => !!(b && network.enabled && n?.online &&
  !n.live?.vip?.networkErrors?.[network.id] &&
  n.live?.interfaces?.some((i:Any) => i.up && i.interface === b.interface && i.address === b.address &&
    (canonicalIPv4CIDR(i.prefix || '') === network.cidr || (i.prefix?.includes(':') && i.prefix.split('/')[1] === network.cidr.split('/')[1]))))

export function Networks({d,reload,add,nodeId}: Any) {
  const [e,set] = useState<Any>(null)
  return <Section title="Service networks" actions={can('admin') && <Button small onClick={() => add ? add() : set(newNetwork(d,'',nodeId))}>Add VLAN / service network</Button>}>
    {!choices(d.networks).length && <p>Create a service network for each isolated subnet or tagged VLAN. The cluster management network keeps its existing addresses.</p>}
    {choices(d.networks).map(([id,title]) => {
      const n=d.networks[id], vips=d.vips.filter((v:Any)=>v.vip.networkId===id)
      return <div key={id} class="mb-4 border-b border-line pb-3 last:border-b-0 last:pb-0">
        <h3>{title} · {n.enabled?'Enabled':'Disabled'}</h3>{n.description && <p>{n.description}</p>}
        <div class="overflow-x-auto mt-2"><table class="tbl"><thead><tr><th>Node</th><th>Service interface</th><th>Fixed address</th><th>Addressing</th><th>Status</th></tr></thead><tbody>
        {Object.entries(n.links).filter(([k])=>!nodeId||nodeId===k).map(([k,b]:[string,Any]) => {
          const node=d.nodes.find((x:Any)=>x.id===k)
          const issue=node?.live?.vip?.networkErrors?.[id]
          const up=linkReady(node,n,b)
          return <tr key={k}><td>{node?.name || k}</td><td class="mono">{b.interface}{b.parent && <span class="block hint">via {b.parent}</span>}</td><td class="mono">{b.address}</td><td>{b.mode}</td><td><State t={!n.enabled?'off':up?'ok':'wait'}>{!n.enabled?'Disabled':up?'Address ready':!node?.online?'Offline':'Waiting for interface'}</State>{issue&&<p class="hint text-err">{issue}</p>}</td></tr>
        })}</tbody></table></div>
        {nodeId&&!n.links[nodeId]&&<p class="hint mt-2">This node is not assigned to this network.</p>}
        <p class="hint mt-2">{vips.length ? 'VIPs: '+vips.map((x:Any)=>x.vip.address).join(', ') : 'No virtual addresses assigned.'}</p>
        {can('admin') && <div class="flex flex-wrap gap-2 mt-2"><Button small onClick={()=>{
          const draft=structuredClone(n)
          if(nodeId&&!draft.links[nodeId]){
            const node=d.nodes.find((x:Any)=>x.id===nodeId)
            const parent=(node?.live?.interfaces??[]).find((i:Any)=>i.address===node.clusterAddr.replace(/:\d+$/,''))?.interface||''
            draft.links[nodeId]={mode:n.vlan?'static':'existing',interface:'',parent:n.vlan?parent:'',address:''}
          }
          set(draft)
        }}>{nodeId&&!n.links[nodeId]?'Assign this node':'Edit'}</Button>
          {!nodeId&&<Button small kind="danger" onClick={()=>confirmThen({title:'Remove '+n.name+'?',body:'Managed VLAN links will be removed. Existing interfaces are retained.',action:'Remove',danger:true,run:async()=>{await api('DELETE','/networks/'+id);await reload()}})}>Remove</Button>}</div>}
      </div>
    })}
    {e && <NetworkEditor d={d} initial={e} close={()=>set(null)} saved={async()=>{set(null);await reload()}}/>}
  </Section>
}

export function NetworkEditor({d,initial,close,saved}: Any) {
  const [e,set] = useState<Any>(initial), act = useAction()
  const change = (p: Any) => set({...e,...p})
  const link = (node: string, patch: Any) => {
    const links = {...e.links}
    if (!patch) delete links[node]
    else links[node] = {...links[node],...patch}
    change({links})
  }
  const save = async () => {
    let network: Any
    const links = Object.fromEntries(Object.entries(e.links).map(([id,b]: [string, Any]) =>
      [id, b.mode === 'existing' ? {...b,parent:''} : b.mode === 'attached' ? b : {...b,interface:'agcm'+e.vlan}]))
    const ok=await act.run(async()=>{
      const payload={...e,links}
      const r=await api('PUT','/networks/'+e.id,payload)
      network={...payload,id:r.id}
    }, 'Network saved')
    if(ok) await saved(network)
  }
  return <Dialog wide title={e.id==='new'?'Add service network':'Edit service network'} onClose={close} footer={<><Button onClick={close} disabled={act.busy}>Cancel</Button><Button kind="primary" busy={act.busy} onClick={()=>{if(e.id==='new'&&!e.enabled)void save();else confirmThen({title:'Apply network settings?',body:'This can create or remove managed interfaces on participating nodes and interrupt service on this network.',action:'Apply',danger:true,run:save})}}>Save network</Button></>}>
      <Problem text={act.error}/>
      <div class="grid sm:grid-cols-2 gap-4">
        <Input label="Network name" value={e.name} onChange={name=>change({name})}/>
        <Input label="Description" value={e.description} onChange={description=>change({description})}/>
        <Input label="Network CIDR" hint="The network address and prefix, such as 172.20.0.0/16." value={e.cidr} onChange={cidr=>change({cidr})}/>
        <NumberInput label="VLAN ID" hint="802.1Q tag; 0 for an untagged existing interface." min={0} max={4094} value={e.vlan} onChange={vlan=>change({vlan})}/>
      </div>
      <p class="hint">Assign a unique reserved address to each participating node, separate from the floating VIPs. A tagged parent must carry this VLAN on the switch or virtual NIC. No gateway or route between VLANs is created.</p>
      {d.nodes.filter((n:Any)=>n.vipCapable).map((n:Any)=>{
        const b=e.links[n.id], existing=b?.mode==='existing', attached=b?.mode==='attached', managed=!existing&&!attached
        const inventory=n.live?.interfaces??[]
        const children=inventory.filter((i:Any)=>i.kind==='vlan'&&i.vlan===e.vlan&&i.parent===b?.parent)
        const child=children[0]
        const childAddress=children.find((i:Any)=>i.address&&canonicalIPv4CIDR(i.prefix||'')===e.cidr&&!(d.vips??[]).some((x:Any)=>x.vip.address.split('/')[0]===i.address))
        const options: [string,string][] = [['','Select interface']]
        for(const i of inventory) {
          if (managed && (i.kind==='vlan'||i.managed)) continue
          if (attached && (i.kind!=='vlan'||i.vlan!==e.vlan||i.managed||i.interface.length>10)) continue
          if(!options.some(([x])=>x===i.interface)) options.push([i.interface,i.interface+' '+(i.vlan?'(VLAN '+i.vlan+') ':'')+(i.prefix||'No address')])
        }
        const current=(managed?b?.parent:b?.interface)||''
        if(current&&!options.some(([x])=>x===current))options.push([current,current+' (unavailable)'])
        return <fieldset key={n.id} class="border-t border-line pt-3"><Check label={n.name} checked={!!b} onChange={on=>link(n.id,on?{mode:e.vlan?'static':'existing',address:'',interface:'',parent:e.vlan?(inventory.find((i:Any)=>i.address===n.clusterAddr.replace(/:\d+$/,''))?.interface||''):''}:null)}/>
          {b&&<div class="grid sm:grid-cols-3 gap-3">
            <Select label="Addressing" value={b.mode} options={[['static','Create tagged VLAN · static IPv4'],['dhcp','Create tagged VLAN · DHCP reservation'],['existing','Use existing fixed address'],['attached','Assign address to existing VLAN']]} onChange={mode=>link(n.id,{mode,interface:'',parent:'',address:''})}/>
            <Select label={managed?'Physical / trunk parent':'Existing interface'} value={current} options={options} onChange={x=>{
              const found=(n.live?.interfaces??[]).find((i:Any)=>i.interface===x&&canonicalIPv4CIDR(i.prefix||'')===e.cidr)
              const item=inventory.find((i:Any)=>i.interface===x)
              link(n.id,existing?{interface:x,address:found?.address||''}:attached?{interface:x,parent:item?.parent||'',address:''}:{parent:x})
            }}/>
            <Input label={b.mode==='dhcp'?'Reserved address':'Fixed address'} value={b.address} onChange={address=>link(n.id,{address})}/>
          </div>}
          {b&&managed&&child&&!child.managed&&<Notice t="warn" title={'VLAN '+e.vlan+' already exists on '+child.interface}>
            Reuse the tagged child rather than adding an identical tag to this parent.
            <div class="flex flex-wrap gap-2 mt-2">{childAddress&&<Button small onClick={()=>link(n.id,{mode:'existing',interface:childAddress.interface,parent:'',address:childAddress.address})}>Use {childAddress.address}</Button>}
            {!childAddress&&child.interface.length<=10&&<Button small onClick={()=>link(n.id,{mode:'attached',interface:child.interface,parent:child.parent,address:b.address})}>Assign fixed address to {child.interface}</Button>}</div>
          </Notice>}
          {b&&existing&&inventory.find((i:Any)=>i.interface===b.interface&&i.vlan)&&<p class="hint mt-2">{b.interface} carries VLAN {inventory.find((i:Any)=>i.interface===b.interface&&i.vlan)?.vlan} on {inventory.find((i:Any)=>i.interface===b.interface&&i.vlan)?.parent||'its configured parent'}.</p>}
          {b&&attached&&<p class="hint mt-2">AGCM adds only its labelled IPv4 address to the existing up interface. Your external VLAN, firewall and other addresses remain under external management.</p>}
          {b&&managed&&<p class="hint mt-2">Creates agcm{e.vlan||'…'} on {b.parent||'the selected parent'}. Untagged addresses and other VLAN tags on that parent are retained.</p>}
        </fieldset>
      })}
      <Check label="Enable network" checked={e.enabled} hint="Creates the configured VLAN links. Existing or externally created interfaces require external isolation. Wait for the per-node status before enabling VIPs." onChange={enabled=>change({enabled})}/>
    </Dialog>
}

export function useClientNetwork(){
  const q=useApi<Any>('/networks',['cluster'],60000), [id,set]=useState('')
  const identify=(client:string)=>{
    return Object.values(q.data??{}).find((n:Any)=>containsIPv4(n.cidr,client)) as Any
  }
  const list=choices(q.data)
  return {
    filter:list.length?<Select label="Client subnet in loaded rows" hint="Matched against current IPv4 ranges. Ingress interface is unknown." value={id} onChange={set} options={[[ '', 'All subnets' ],...list,['unknown','Unknown']]}/>:null,
    match:(ip:string)=>!list.length||!id||(identify(ip)?.id??'unknown')===id,
    label:(ip:string)=>list.length?<div class="hint">{describe(identify(ip))||'Unknown subnet'}</div>:null
  }
}


export function VLANsPage(){
  const q=useApi<Any>('/vips',['vip','cluster','status'],15000)
  return <Page title="Networks & VLANs" about="Manage tagged and untagged DNS service networks independently of virtual addresses."><Data q={q} skeleton="table">{d=><Networks d={d} reload={q.reload}/>}</Data></Page>
}

export function NodeNetworks({node}: {node:Any}){
  const q=useApi<Any>('/vips',['vip','cluster','status'],10000)
  const [edit,setEdit]=useState<Any>(null)
  const inventory=node.live?.interfaces??[]
  return <Data q={q}>{d=><>
    <Section title="Network interfaces" actions={can('admin')&&node.vipCapable&&<Button small onClick={()=>setEdit(newNetwork(d,'',node.id))}>Add VLAN</Button>}>
      {!inventory.length?<Empty>No interface inventory has been received.</Empty>:<div class="overflow-x-auto"><table class="tbl"><thead><tr><th>Interface</th><th>Address</th><th>Type / parent</th><th>Status</th><th></th></tr></thead><tbody>{inventory.map((i:Any,index:number)=><tr key={i.interface+'-'+i.prefix}><td class="mono">{i.interface}</td><td class="mono">{i.prefix||'No address'}</td><td>{i.vlan?'VLAN '+i.vlan+' · '+(i.parent||'Unknown parent'):i.kind||'Untagged / physical'}{i.managed&&<div class="hint">AGCM-managed</div>}</td><td><State t={i.up?'ok':'off'}>{i.up?'Up':'Down'}</State></td><td class="num">{can('admin')&&node.vipCapable&&!i.vlan&&!i.managed&&inventory.findIndex((x:Any)=>x.interface===i.interface)===index&&<Button small onClick={()=>setEdit(newNetwork(d,'',node.id,i.interface))}>Add tagged VLAN</Button>}</td></tr>)}</tbody></table></div>}
      <p class="hint mt-3">A physical adapter can carry untagged management traffic and multiple tagged VLANs at once. Each tagged child has its own address and prefix.</p>
    </Section>
    <Networks d={d} nodeId={node.id} reload={q.reload} add={()=>setEdit(newNetwork(d,'',node.id))}/>
    <p class="hint"><Link to="/networks">All service networks</Link> · <Link to="/vips">Virtual IPs</Link></p>
    {edit&&<NetworkEditor d={d} initial={edit} close={()=>setEdit(null)} saved={async()=>{setEdit(null);await q.reload()}}/>}
  </>}</Data>
}
