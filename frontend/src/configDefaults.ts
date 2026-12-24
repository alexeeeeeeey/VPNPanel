export const builtinHints = {
  server: {
    '&CLIENTS_MAIN': 'Активные пользователи с основным UUID',
    '&CLIENTS_LIMITED': 'Пользователи с дополнительным UUID и доступной квотой',
  },
  client: {
    '&UUID': 'Основной UUID пользователя',
    '&UUID_LIMITED': 'UUID для подключения с квотой',
  },
}

export const geoBase = 'https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download'

export function statsConfig(address: string) {
  return {
    api: { tag: 'api', listen: address || '127.0.0.1:10085', services: ['StatsService', 'HandlerService'] },
    stats: {},
    policy: { levels: { '0': { statsUserUplink: true, statsUserDownlink: true, statsUserOnline: true } } },
  }
}

const stream = { network: 'tcp', security: 'reality' }
const flow = 'xtls-rprx-vision'
const sniffing = { enabled: true, destOverride: ['http', 'tls'], routeOnly: true }
const direct = { tag: 'direct', protocol: 'freedom' }
const block = { tag: 'block', protocol: 'blackhole' }
const log = { loglevel: 'warning' }
const port = 443
const domain = 'SNI_DOMAIN'
const shortId = 'SHORT_ID'

function serverConfig(address: string) {
  return {
    log: { ...log, access: 'none' },
    ...statsConfig(address),
    inbounds: [
      {
        tag: 'main-in', listen: 'INBOUND_IP', port, protocol: 'vless',
        settings: { decryption: 'none', flow, clients: '&CLIENTS_MAIN' },
        streamSettings: {
          ...stream,
          realitySettings: {
            target: '127.0.0.1:9443',
            serverNames: [domain],
            privateKey: 'PRIVATE_KEY',
            shortIds: [shortId],
          },
        },
        sniffing,
      },
    ],
    outbounds: [{ ...direct, sendThrough: 'OUTBOUND_IP' }, block],
    routing: {
      domainStrategy: 'AsIs',
      rules: [
        { type: 'field', ip: ['geoip:private'], outboundTag: block.tag },
        { type: 'field', protocol: ['bittorrent'], outboundTag: block.tag },
        { type: 'field', network: 'tcp,udp', outboundTag: direct.tag },
      ],
    },
  }
}

const clientConfig = {
  remarks: 'PROFILE_NAME',
  log,
  inbounds: [{
    tag: 'socks-in', listen: '127.0.0.1', port: 10808, protocol: 'socks',
    settings: { auth: 'noauth', udp: true },
    sniffing,
  }],
  outbounds: [
    {
      tag: 'proxy', protocol: 'vless',
      settings: {
        vnext: [{
          address: 'SERVER_ADDRESS', port,
          users: [{ id: '&UUID', encryption: 'none', flow }],
        }],
      },
      streamSettings: {
        ...stream,
        realitySettings: { fingerprint: 'chrome', serverName: domain, publicKey: 'PUBLIC_KEY', shortId },
      },
    },
    direct,
  ],
  routing: {
    domainStrategy: 'AsIs',
    rules: [
      { type: 'field', domain: ['domain:ru', 'domain:xn--p1ai', 'domain:su', 'geosite:category-ru'], outboundTag: direct.tag },
      { type: 'field', ip: ['geoip:private', 'geoip:ru'], outboundTag: direct.tag },
      { type: 'field', network: 'tcp,udp', outboundTag: 'proxy' },
    ],
  },
}

export function defaultConfig(kind: 'client' | 'server', address: string) {
  return JSON.stringify(kind === 'client' ? clientConfig : serverConfig(address), null, 2)
}
