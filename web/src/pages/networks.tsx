import { useState } from 'preact/hooks'
import { Any, api, can, useApi } from '../lib'
import { Button, Check, confirmThen, Dialog, Input, NumberInput, Problem, Section, Select, State, useAction } from '../ui'

import { canonicalIPv4CIDR, containsIPv4 } from './network-address'

export const describe = (n: Any) => n ? [n.name, n.vlan ? 'VLAN ' + n.vlan : '', n.cidr].filter(Boolean).join(' · ') : ''
export const choices = (networks: Any): [string,string][] => Object.values(networks ?? {}).map((n: Any) => [n.id, describe(n)])
export const newNetwork = (d: Any, address = '') => {
  const cidr = canonicalIPv4CIDR(address)
  const links = Object.fromEntries(d.nodes.filter((n: Any) => n.vipCapable).map((n: Any) => {
    const existing = (n.live?.interfaces ?? []).find((i: Any) => i.up && canonicalIPv4CIDR(i.prefix || '') === cidr && !!cidr && !(d.vips ?? []).some((v: Any) => v.vip.address.split('/')[0] === i.address) && i.address !== address.split('/')[0])
    const mgmt = (n.live?.interfaces ?? []).find((i: Any) => i.address === n.clusterAddr.replace(/:\d+$/, ''))
    return [n.id, existing ? {mode:'existing',address:existing.address,interface:existing.interface,parent:''} : {mode:'static',address:'',interface:'',parent:mgmt?.interface || ''}]
  }))
  return {id:'new',name:'',description:'',vlan:0,cidr,enabled:false,links:address ? links : {}}
}

export const linkReady = (n: Any, network: Any, b: Any) => !!(b && network.enabled && n?.online &&
  !n.live?.vip?.networkErrors?.[network.id] &&
  n.live?.interfaces?.some((i:Any) => i.up && i.interface === b.interface && i.address === b.address &&
    (canonicalIPv4CIDR(i.prefix || '') === network.cidr || (i.prefix?.includes(':') && i.prefix.split('/')[1] === network.cidr.split('/')[1]))))

export function Networks({d,reload,add}: Any) {
  const [e,set] = useState<Any>(null)
  return <Section title="Service networks" actions={can('admin') && <Button small onClick={() => add ? add() : set(newNetwork(d))}>Add network</Button>}>
    {!choices(d.networks).length && <p>Create a service network for each isolated subnet or tagged VLAN. The cluster management network keeps its existing addresses.</p>}
    {choices(d.networks).map(([id,title]) => {
      const n=d.networks[id], vips=d.vips.filter((v:Any)=>v.vip.networkId===id)
      return <div key={id} class="mb-4 border-b border-line pb-3 last:border-b-0 last:pb-0">
        <h3>{title} · {n.enabled?'Enabled':'Disabled'}</h3>{n.description && <p>{n.description}</p>}
        <div class="overflow-x-auto mt-2"><table class="tbl"><thead><tr><th>Node</th><th>Service interface</th><th>Fixed address</th><th>Addressing</th><th>Status</th></tr></thead><tbody>
        {Object.entries(n.links).map(([k,b]:[string,Any]) => {
          const node=d.nodes.find((x:Any)=>x.id===k)
          const issue=node?.live?.vip?.networkErrors?.[id]
          const up=linkReady(node,n,b)
          return <tr key={k}><td>{node?.name || k}</td><td class="mono">{b.interface}{b.parent && <span class="block hint">via {b.parent}</span>}</td><td class="mono">{b.address}</td><td>{b.mode}</td><td><State t={!n.enabled?'off':up?'ok':'wait'}>{!n.enabled?'Disabled':up?'Address ready':!node?.online?'Offline':'Waiting for interface'}</State>{issue&&<p class="hint text-err">{issue}</p>}</td></tr>
        })}</tbody></table></div>
        <p class="hint mt-2">{vips.length ? 'VIPs: '+vips.map((x:Any)=>x.vip.address).join(', ') : 'No virtual addresses assigned.'}</p>
        {can('admin') && <div class="flex flex-wrap gap-2 mt-2"><Button small onClick={()=>set(structuredClone(n))}>Edit</Button>
          <Button small kind="danger" onClick={()=>confirmThen({title:'Remove '+n.name+'?',body:'Managed VLAN links will be removed. Existing interfaces are retained.',action:'Remove',danger:true,run:async()=>{await api('DELETE','/networks/'+id);await reload()}})}>Remove</Button></div>}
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
      [id, b.mode === 'existing' ? {...b,parent:''} : {...b,interface:'agcm'+e.vlan}]))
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
        const b=e.links[n.id], existing=b?.mode==='existing'
        const options: [string,string][] = [['','Select interface']]
        for(const i of n.live?.interfaces ?? []) if(!options.some(([x])=>x===i.interface)) options.push([i.interface,i.interface+' '+(i.prefix||'No address')])
        const current=(existing?b?.interface:b?.parent)||''
        if(current&&!options.some(([x])=>x===current))options.push([current,current+' (unavailable)'])
        return <fieldset key={n.id} class="border-t border-line pt-3"><Check label={n.name} checked={!!b} onChange={on=>link(n.id,on?{mode:'existing',address:'',interface:'',parent:''}:null)}/>
          {b&&<div class="grid sm:grid-cols-3 gap-3">
            <Select label="Addressing" value={b.mode} options={[['existing','Existing interface'],['static','Managed static IPv4'],['dhcp','Managed DHCP reservation']]} onChange={mode=>link(n.id,{mode,interface:'',parent:'',address:''})}/>
            <Select label={existing?'Interface':'Tagged parent'} value={current} options={options} onChange={x=>{
              const found=(n.live?.interfaces??[]).find((i:Any)=>i.interface===x&&canonicalIPv4CIDR(i.prefix||'')===e.cidr)
              link(n.id,existing?{interface:x,address:found?.address||''}:{parent:x})
            }}/>
            <Input label={b.mode==='dhcp'?'Reserved address':'Fixed address'} value={b.address} onChange={address=>link(n.id,{address})}/>
          </div>}
        </fieldset>
      })}
      <Check label="Enable network" checked={e.enabled} hint="Creates the configured VLAN links. Existing interfaces require external isolation. Wait for the per-node status before enabling VIPs." onChange={enabled=>change({enabled})}/>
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

