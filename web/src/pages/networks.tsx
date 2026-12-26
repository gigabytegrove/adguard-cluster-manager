import { useState } from 'preact/hooks'
import { Any, api, can, useApi } from '../lib'
import { Button, Check, confirmThen, Dialog, Input, NumberInput, Problem, Section, Select, useAction } from '../ui'

export const describe = (n: Any) => n ? [n.name, n.vlan ? 'VLAN ' + n.vlan : '', n.cidr].filter(Boolean).join(' · ') : ''
export const choices = (networks: Any): [string,string][] => Object.values(networks ?? {}).map((n: Any) => [n.id, describe(n)])
export function Networks({d,reload}: Any) {
  const [e,set] = useState<Any>(null), act = useAction()
  const change = (p: Any) => set({...e,...p})
  const link = (node: string, patch: Any) => {
    const links = {...e.links}
    if (!patch) delete links[node]
    else links[node] = {...links[node],...patch}
    change({links})
  }
  const save = async () => {
    const links = Object.fromEntries(Object.entries(e.links).map(([id,b]: [string, Any]) =>
      [id, b.mode === 'existing' ? {...b,parent:''} : {...b,interface:'agcm'+e.vlan}]))
    if (await act.run(() => api('PUT','/networks/'+e.id,{...e,links}), 'Network saved')) { set(null); await reload() }
  }
  return <Section title="Service networks" actions={can('admin') && <Button small onClick={() => set({id:'new',name:'',description:'',vlan:0,cidr:'',enabled:false,links:{}})}>Add network</Button>}>
    {!choices(d.networks).length && <p>Use a separate network for DNS clients on another VLAN. Existing cluster addresses keep their settings.</p>}
    {choices(d.networks).map(([id,title]) => {
      const n=d.networks[id]
      return <div key={id} class="mb-3"><h3>{title} · {n.enabled?'Enabled':'Disabled'}</h3><p>{n.description}</p>
        {Object.entries(n.links).map(([k,b]:[string,Any]) => {
          const node=d.nodes.find((x:Any)=>x.id===k)
          const up=node?.online && node.live?.interfaces?.some((i:Any)=>i.up && i.interface===b.interface && i.address===b.address)
          return <p key={k}>{node?.name || k} · {b.interface} · {b.address} · {b.mode} · {up?'Address present':'Address unavailable'}</p>
        })}
        {can('admin') && <div class="flex gap-2 mt-2"><Button small onClick={()=>set(structuredClone(n))}>Edit</Button>
          <Button small kind="danger" onClick={()=>confirmThen({title:'Remove '+n.name+'?',body:'Managed VLAN links will be removed. Existing interfaces are retained.',action:'Remove',danger:true,run:async()=>{await api('DELETE','/networks/'+id);await reload()}})}>Remove</Button></div>}
      </div>
    })}
    {e && <Dialog wide title={e.id==='new'?'Add service network':'Edit service network'} onClose={()=>set(null)} footer={<><Button onClick={()=>set(null)}>Cancel</Button><Button kind="primary" busy={act.busy} onClick={()=>{if(e.id==='new'&&!e.enabled)void save();else confirmThen({title:'Apply network settings?',body:'This can create or remove managed interfaces on participating nodes and interrupt service on this network.',action:'Apply',danger:true,run:save})}}>Save</Button></>}>
      <Problem text={act.error}/>
      <div class="grid sm:grid-cols-2 gap-4">
        <Input label="Network name" value={e.name} onChange={name=>change({name})}/>
        <Input label="Description" value={e.description} onChange={description=>change({description})}/>
        <Input label="Network CIDR" value={e.cidr} onChange={cidr=>change({cidr})}/>
        <NumberInput label="VLAN ID" hint="Use 0 for an untagged interface." min={0} max={4094} value={e.vlan} onChange={vlan=>change({vlan})}/>
      </div>
      {d.nodes.filter((n:Any)=>n.vipCapable).map((n:Any)=>{
        const b=e.links[n.id], existing=b?.mode==='existing'
        const options: [string,string][] = [['','Select interface']]
        for(const i of n.live?.interfaces ?? []) if(!options.some(([x])=>x===i.interface))options.push([i.interface,i.interface+' '+(i.prefix||'No address')])
        const current=(existing?b?.interface:b?.parent)||''
        if(current&&!options.some(([x])=>x===current))options.push([current,current+' (unavailable)'])
        return <div key={n.id} class="mt-3"><Check label={n.name} checked={!!b} onChange={on=>link(n.id,on?{mode:'existing',address:'',interface:'',parent:''}:null)}/>
          {b&&<div class="grid sm:grid-cols-3 gap-3">
            <Select label="Addressing" value={b.mode} options={[['existing','Existing interface'],['static','Managed static IPv4'],['dhcp','Managed DHCP reservation']]} onChange={mode=>link(n.id,{mode,interface:'',parent:''})}/>
            <Select label={existing?'Interface':'Tagged parent'} value={current} options={options} onChange={x=>link(n.id,existing?{interface:x}:{parent:x})}/>
            <Input label={b.mode==='dhcp'?'Reserved address':'Fixed address'} value={b.address} onChange={address=>link(n.id,{address})}/>
          </div>}
        </div>
      })}
      <Check label="Enable network" checked={e.enabled} hint="Managed links require tagged connectivity. Only use existing links with service isolation already configured." onChange={enabled=>change({enabled})}/>
    </Dialog>}
  </Section>
}

function ipv4(s:string) {
  const parts=(s||'').split('.')
  return parts.length===4 && parts.every(x=>/^\d{1,3}$/.test(x)&&Number(x)<256) ? parts.reduce((v,x)=>v*256+Number(x),0) : null
}
export function useClientNetwork(){
  const q=useApi<Any>('/networks',['cluster'],60000), [id,set]=useState('')
  const identify=(client:string)=>{
    const x=ipv4(client)
    if(x===null)return undefined
    return Object.values(q.data??{}).find((n:Any)=>{
      const [addr,bits]=n.cidr.split('/'), y=ipv4(addr)
      return y!==null && (x >>> (32-Number(bits)))===(y >>> (32-Number(bits)))
    }) as Any
  }
  const list=choices(q.data)
  return {
    filter:list.length?<Select label="Client subnet in loaded rows" hint="Matched against current IPv4 ranges. Ingress interface is unknown." value={id} onChange={set} options={[[ '', 'All subnets' ],...list,['unknown','Unknown']]}/>:null,
    match:(ip:string)=>!list.length||!id||(identify(ip)?.id??'unknown')===id,
    label:(ip:string)=>list.length?<div class="hint">{describe(identify(ip))||'Unknown subnet'}</div>:null
  }
}
