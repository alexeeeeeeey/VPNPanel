import test from 'node:test'
import assert from 'node:assert/strict'
import { defaultConfig } from '../src/configDefaults.ts'

test('SelfSNI defaults pair the public VLESS endpoint and keep the API on the selected address', () => {
  const server = JSON.parse(defaultConfig('server', '127.0.0.1:23456'))
  const client = JSON.parse(defaultConfig('client', ''))
  const inbound = server.inbounds[0]
  const outbound = client.outbounds[0]
  const peer = outbound.settings.vnext[0]
  assert.equal(inbound.listen, '0.0.0.0')
  assert.equal(inbound.streamSettings.network, 'tcp')
  assert.equal(outbound.streamSettings.network, 'tcp')
  assert.equal(peer.address, 'example.com')
  assert.deepEqual(JSON.stringify(client).match(/[&$][A-Z][A-Z0-9_]*/g), ['&UUID'])
  assert.equal(outbound.streamSettings.realitySettings.publicKey, '')
  assert.equal(peer.port, inbound.port)
  assert.equal(peer.users[0].id, '&UUID')
  assert.equal(inbound.settings.clients, '&CLIENTS_MAIN')
  assert.equal(inbound.streamSettings.realitySettings.target, '127.0.0.1:9443')
  assert.equal(outbound.streamSettings.realitySettings.serverName, inbound.streamSettings.realitySettings.serverNames[0])
  assert.equal(outbound.streamSettings.realitySettings.shortId, inbound.streamSettings.realitySettings.shortIds[0])
  assert.doesNotMatch(JSON.stringify(client), /PRIVATE_KEY/)
  assert.equal(server.api.listen, '127.0.0.1:23456')
  assert.ok(server.api.services.includes('StatsService'))
  assert.ok(server.policy.levels[0].statsUserOnline)
  assert.ok(server.policy.levels[0].statsUserUplink)
  assert.ok(server.policy.levels[0].statsUserDownlink)
})

test('Vision matches on both sides and server restrictions precede direct forwarding', () => {
  const server = JSON.parse(defaultConfig('server', ''))
  const client = JSON.parse(defaultConfig('client', ''))
  const inbound = server.inbounds[0]
  assert.equal(inbound.settings.flow, 'xtls-rprx-vision')
  assert.equal(client.outbounds[0].settings.vnext[0].users[0].flow, inbound.settings.flow)
  assert.equal(inbound.sniffing.enabled, true)
  assert.equal(inbound.sniffing.routeOnly, true)
  assert.equal(server.outbounds[0].protocol, 'freedom')
  const blocked = server.outbounds.find(out => out.protocol === 'blackhole')
  assert.deepEqual(server.routing.rules.find(rule => rule.ip?.includes('geoip:private')).outboundTag, blocked.tag)
  assert.equal(server.routing.rules.find(rule => rule.protocol?.includes('bittorrent')).outboundTag, blocked.tag)
})

test('client keeps SOCKS local and sends unmatched traffic through VLESS', () => {
  const client = JSON.parse(defaultConfig('client', ''))
  assert.equal(client.remarks, 'example.com')
  assert.equal(client.inbounds.length, 1)
  const [socks] = client.inbounds
  assert.equal(socks.listen, '127.0.0.1')
  assert.equal(socks.port, 10808)
  assert.equal(socks.protocol, 'socks')
  assert.equal(socks.settings.udp, true)
  assert.equal(socks.sniffing.enabled, true)
  const [domains, ips, fallback] = client.routing.rules
  assert.ok(domains.domain.includes('geosite:category-ru'))
  assert.equal(domains.outboundTag, 'direct')
  assert.deepEqual(ips.ip, ['geoip:ru'])
  assert.equal(ips.outboundTag, 'direct')
  assert.equal(fallback.network, 'tcp,udp')
  assert.equal(fallback.outboundTag, client.outbounds.find(out => out.protocol === 'vless').tag)
})
