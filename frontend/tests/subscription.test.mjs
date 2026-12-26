import test from 'node:test'
import assert from 'node:assert/strict'
import { subscriptionBase } from '../src/subscription.ts'

const settings = { ip: '0.0.0.0', port: 9090, path: '/sub', public_url: '' }

test('a stopped listener has no usable link, even with a public URL', () => {
  const state = { running: false, settings: { ...settings, public_url: 'https://vpn.example/links/' } }
  assert.equal(subscriptionBase(state, 'localhost'), '')
  assert.equal(subscriptionBase({ ...state, running: true }, 'localhost'), 'https://vpn.example/links')
})

test('wildcards use the panel host and IPv6 literals are bracketed exactly once', () => {
  const base = (ip, host) => subscriptionBase({ running: true, settings: { ...settings, ip } }, host)
  assert.equal(base('0.0.0.0', 'vpn.example'), 'http://vpn.example:9090/sub')
  assert.equal(base('::', '[2001:db8::1]'), 'http://[2001:db8::1]:9090/sub')
  assert.equal(base('2001:db8::2', 'vpn.example'), 'http://[2001:db8::2]:9090/sub')
})
