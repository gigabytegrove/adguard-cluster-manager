import {test} from 'node:test'
import assert from 'node:assert/strict'
import {toggleAddresses,moveAddress,appendCustom} from '../src/pages/resolver-list.ts'
test('multiple providers retain existing custom entries and avoid duplicates',()=>{
  const custom=['192.0.2.1@853#dns.example.net']
  const a=['1.1.1.1@853#one.one.one.one','1.0.0.1@853#one.one.one.one']
  const b=['9.9.9.9@853#dns.quad9.net','149.112.112.112@853#dns.quad9.net']
  const both=toggleAddresses(toggleAddresses(custom,a,true),b,true)
  assert.deepEqual(both,[...custom,...a,...b])
  assert.deepEqual(toggleAddresses(both,a,true),both)
  assert.deepEqual(toggleAddresses(both,a,false),[...custom,...b])
  assert.equal(custom.length,1)
})
test('ordering and adding custom input preserve every other entry',()=>{
  const a=['a','b','c']
  assert.deepEqual(moveAddress(a,2,-1),['a','c','b'])
  assert.deepEqual(moveAddress(a,0,-1),a)
  assert.deepEqual(appendCustom(a,' d\r\n b\n\n e '),['a','b','c','d','e'])
  assert.deepEqual(a,['a','b','c'])
})
