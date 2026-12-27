import {test} from 'node:test'
import assert from 'node:assert/strict'
import {summarizeUpdates,selectedUpdates} from '../src/pages/update-state.ts'
const c=(key,extra={})=>({key,name:key,installed:'1',available:'2',update:true,supported:true,major:false,...extra})
const n=(name,data,ok=true)=>({node:name,name,ok,data})
test('on-demand maintenance does not count as a software update',()=>{
  const s=summarizeUpdates([n('dns1',[c('manager',{update:false,available:'1'}),c('os'),c('reboot')])])
  assert.equal(s.targets.length,0);assert.equal(s.affected,0);assert.deepEqual(selectedUpdates(s.options,null),[])
})
test('same release is grouped across nodes and different target versions remain visible',()=>{
  const s=summarizeUpdates([n('dns1',[c('manager')]),n('dns2',[c('manager'),c('unbound',{available:'3'})]),n('dns3',[c('unbound',{available:'4',major:true})])])
  assert.equal(s.affected,3);assert.deepEqual(s.targets[0].nodes,['dns1','dns2']);assert.equal(s.targets.length,3)
  assert.equal(s.options.find(x=>x.key==='unbound').available,'3, 4')
  assert.deepEqual(selectedUpdates(s.options,null),['manager'])
  assert.deepEqual(selectedUpdates(s.options,['removed','unbound']),['unbound'])
})
test('unreachable nodes and unknown sources never imply all up to date',()=>{
  const s=summarizeUpdates([n('dns1',[c('manager',{available:'',update:false}),c('adguard',{supported:false})]),n('dns2',null,false)])
  assert.equal(s.incomplete,true);assert.equal(s.targets.length,0);assert.equal(s.external.length,1)
  assert.equal(summarizeUpdates([]).incomplete,true)
})
