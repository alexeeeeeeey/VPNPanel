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

export function statsConfig(address: string) {
  return {
    stats: {},
    api: { tag: 'api', listen: address || '127.0.0.1:10085', services: ['StatsService'] },
    policy: { levels: { '0': { statsUserUplink: true, statsUserDownlink: true, statsUserOnline: true } } },
  }
}

const stream = { network: 'tcp', security: 'reality' }
const flow = 'xtls-rprx-vision'
const sniffing = { enabled: true, destOverride: ['http', 'tls', 'quic'], routeOnly: true }
const direct = { protocol: 'freedom', tag: 'direct' }

function serverConfig(address: string) {
  return {
    log: { access: 'none', loglevel: 'warning' },
    ...statsConfig(address),
    inbounds: [{
      tag: 'main', listen: '0.0.0.0', port: 443, protocol: 'vless',
      settings: { clients: '&CLIENTS_MAIN', decryption: 'none', flow },
      streamSettings: {
        ...stream,
        realitySettings: {
          target: '127.0.0.1:9443', serverNames: ['example.com'],
          privateKey: '', shortIds: [''],
        },
      },
      sniffing,
    }],
    outbounds: [direct, { tag: 'blocked', protocol: 'blackhole' }],
    routing: {
      domainStrategy: 'AsIs',
      rules: [
        { type: 'field', ip: ['geoip:private'], outboundTag: 'blocked' },
        { type: 'field', protocol: ['bittorrent'], outboundTag: 'blocked' },
      ],
    },
  }
}

const clientConfig = {
  remarks: 'example.com',
  inbounds: [{
    tag: 'mixed', listen: '127.0.0.1', port: 10808, protocol: 'socks',
    settings: { auth: 'noauth', udp: true },
    sniffing,
  }],
  outbounds: [
    {
      tag: 'proxy', protocol: 'vless',
      settings: {
        vnext: [{
          address: 'example.com', port: 443,
          users: [{ id: '&UUID', encryption: 'none', flow }],
        }],
      },
      streamSettings: {
        ...stream,
        realitySettings: {
          fingerprint: 'chrome', serverName: 'example.com',
          publicKey: '', shortId: '',
        },
      },
    },
    direct,
    { tag: 'block', protocol: 'blackhole', settings: { response: { type: 'http' } } },
  ],
  routing: {
    domainStrategy: 'AsIs',
    rules: [
      {
        type: 'field',
        domain: [
          'domain:ru', 'domain:xn--p1ai', 'domain:su', 'domain:2gis.com', 'domain:vk.com',
          'domain:vkuseraudio.net', 'domain:vkuser.net', 'domain:yastatic.net', 'domain:yandex.net',
          'domain:wildberries.net', 'domain:wb.ru', 'geosite:category-ru', 'domain:ozonusercontent.com',
        ],
        outboundTag: 'direct',
      },
      { type: 'field', ip: ['geoip:ru'], outboundTag: 'direct' },
      { type: 'field', network: 'tcp,udp', outboundTag: 'proxy' },
    ],
  },
}

export function defaultConfig(kind: 'client' | 'server', address: string) {
  return JSON.stringify(kind === 'client' ? clientConfig : serverConfig(address), null, 2)
}
