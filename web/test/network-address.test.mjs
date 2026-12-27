import { test } from 'node:test'
import assert from 'node:assert/strict'
import { canonicalIPv4CIDR, containsIPv4 } from '../src/pages/network-address.ts'
test('Smart Home /16 is not the management network or /24',()=>{
  assert.equal(canonicalIPv4CIDR('172.20.0.2/16'),'172.20.0.0/16')
  assert.equal(canonicalIPv4CIDR('172.20.0.3/16'),'172.20.0.0/16')
  assert.equal(containsIPv4('172.20.0.0/16','172.20.200.15'),true)
  assert.equal(containsIPv4('172.20.0.0/16','192.168.0.252'),false)
  assert.equal(containsIPv4('172.20.0.0/24','172.20.200.15'),false)
})
test('reject malformed inputs, match /32, preserve unsigned addresses',()=>{
  for(const x of ['172.20.0.2','172.20.0.2/0','256.20.0.2/16','172.20.0.2/33','172.20.0.2/16/1']) assert.equal(canonicalIPv4CIDR(x),'')
  assert.equal(canonicalIPv4CIDR('192.168.0.250/32'),'192.168.0.250/32')
  assert.equal(containsIPv4('192.168.0.0/24','192.168.0.252'),true)
  assert.equal(containsIPv4('192.168.0.250/32','192.168.0.252'),false)
})
