import { useState } from 'preact/hooks'
import { Any, api, can, go, policyID, selectPolicy, useApi } from '../lib'
import { Button, confirmThen, Data, Dialog, Empty, Input, Link, Notice, Page, Problem, Section, Select, State, useAction } from '../ui'

export function Policies() {
  const q = useApi<Any>('/policies', ['cluster','config'], 15000)
  const nodes = useApi<Any[]>('/nodes', ['cluster','status','sync'], 15000)
  const vips = useApi<Any>('/vips', ['cluster','vip'], 15000)
  const [edit,setEdit] = useState<Any>(null)
  const act = useAction()
  const download = async (id:string) => {
    const data=await api('GET','/policies/'+id+'/export')
    const url=URL.createObjectURL(new Blob([JSON.stringify(data,null,2)],{type:'application/json'}))
    const a=document.createElement('a');a.href=url;a.download='agcm-'+id+'.json';a.click();setTimeout(()=>URL.revokeObjectURL(url),1000)
  }
  return <Page title="DNS policies" about="Each policy keeps its own filters, DNS records and resolver settings. Only nodes assigned to that policy can serve its floating addresses."
    actions={can('admin') && q.data?.ready && <Button kind="primary" onClick={()=>setEdit({name:'',source:policyID(),sections:undefined})}>Create policy</Button>}>
    <Problem text={act.error}/>
    <Data q={q}>{d=><>
      {!d.ready&&<Notice t="warn" title="Update every node before creating additional policies">The existing cluster continues to work as before. Open <Link to="/updates">Updates</Link> to finish the rollout.</Notice>}
      {d.policies.map((p:Any)=><Section key={p.id} title={p.name} about={`Revision ${p.revision} · ${p.nodes.length} DNS nodes · ${p.vips.length} virtual addresses`}
        actions={<><Button small onClick={()=>selectPolicy(p.id,'/filtering')}>Edit DNS settings</Button>{can('admin')&&<><Button small onClick={()=>void act.run(()=>download(p.id))}>Export</Button><Button small disabled={!d.ready} onClick={()=>setEdit({id:p.id,name:p.name})}>Rename</Button>{p.id!=='default'&&<Button small kind="danger" disabled={!d.ready||p.nodes.length>0||p.vips.length>0} onClick={()=>confirmThen({title:'Delete '+p.name+'?',body:'Its configuration and revision history will be removed. Export it first if you need a copy.',action:'Delete policy',danger:true,run:async()=>{await api('DELETE','/policies/'+p.id);if(policyID()===p.id)selectPolicy('default','/policies');else await q.reload()}})}>Delete</Button>}</>}</>}>
        <div class="grid sm:grid-cols-2 gap-5">
          <div><h3 class="mb-2">DNS nodes</h3>{p.nodes.length?p.nodes.map((id:string)=>{const n=nodes.data?.find(x=>x.id===id);return <div key={id} class="flex justify-between gap-2 py-1.5 border-b border-line"><Link to={'/nodes/'+id+'?tab=config'}>{n?.name??id}</Link><State t={n?.online&&n.live?.sync.status==='synced'?'ok':'wait'}>{n?.online?n.live?.sync.status??'Checking':'Offline'}</State></div>}):<Empty>No nodes yet. Add a node and select this policy.</Empty>}</div>
          <div><h3 class="mb-2">Virtual addresses</h3>{p.vips.length?p.vips.map((id:string)=>{const v=vips.data?.vips.find((x:Any)=>x.vip.id===id);return <div key={id} class="flex justify-between gap-2 py-1.5 border-b border-line"><Link to="/vips">{v?.vip.address??id}</Link><State t={v?.owners?.length?'ok':'wait'}>{v?.owners?.length?'In service':'No owner'}</State></div>}):<Empty>No virtual addresses assigned.</Empty>}</div>
        </div>
      </Section>)}
      {edit&&<EditPolicy edit={edit} policies={d.policies} close={()=>setEdit(null)} saved={async()=>{setEdit(null);await q.reload()}}/>}
    </>}</Data>
    <p class="hint">A DNS node runs one policy at a time. To preserve an existing AdGuard Home configuration as its own policy, use Nodes → Add node → Adopt as a new policy.</p>
  </Page>
}

function EditPolicy({edit,policies,close,saved}:Any){
  const [f,set]=useState(edit),act=useAction()
  return <Dialog title={f.id?'Rename policy':'Create DNS policy'} onClose={close} footer={<><Button onClick={close}>Cancel</Button><Button kind="primary" busy={act.busy} disabled={!f.name.trim()} onClick={()=>void act.run(async()=>{await api(f.id?'PATCH':'POST',f.id?'/policies/'+f.id:'/policies',f.id?{name:f.name}:{name:f.name,source:f.source,sections:f.sections});await saved()},'Policy saved')}>Save</Button></>}>
    <Problem text={act.error}/><Input label="Policy name" value={f.name} onChange={name=>set({...f,name})} autofocus/>
    {!f.id&&<><Select label="Start with a copy of" value={f.source} options={policies.map((p:Any)=>[p.id,p.name])} onChange={source=>set({...f,source})}/>
      <label class="btn">Import exported policy (optional)<input class="sr-only" type="file" accept=".json,application/json" onChange={e=>{const file=e.currentTarget.files?.[0];if(file)void act.run(async()=>{const data=JSON.parse(await file.text());if(!data.sections||typeof data.sections!=='object'||Array.isArray(data.sections))throw Error('The file does not contain an AGCM policy');set({...f,name:data.name||f.name,sections:data.sections})})}}/></label>
      {f.sections&&<Notice t="ok" title="Policy imported">The imported settings will be used to create a new policy.</Notice>}
      <p class="hint">Creating a policy does not change any current DNS server. Assign a node when you are ready.</p></>}
  </Dialog>
}
