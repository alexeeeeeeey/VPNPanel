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

export const placeholders = {
  server: {
    INBOUND_IP: 'Адрес сервера для входящих подключений на порту 443.',
    OUTBOUND_IP: 'Адрес сервера для выхода в интернет.',
    SNI_DOMAIN: 'Домен для SelfSNI на 127.0.0.1:9443.',
    PRIVATE_KEY: 'Закрытый ключ REALITY.',
    SHORT_ID: 'Короткий идентификатор REALITY.',
  },
  client: {
    PROFILE_NAME: 'Название профиля в приложении.',
    SERVER_ADDRESS: 'Входной IP или домен сервера.',
    SNI_DOMAIN: 'Домен SNI из конфига сервера.',
    PUBLIC_KEY: 'Публичный ключ REALITY сервера.',
    SHORT_ID: 'Один из коротких идентификаторов сервера.',
  },
}

const templateFields: Record<'client' | 'server', Record<string, string>> = {
  server: { listen: 'INBOUND_IP', sendThrough: 'OUTBOUND_IP', serverNames: 'SNI_DOMAIN', privateKey: 'PRIVATE_KEY', shortIds: 'SHORT_ID' },
  client: { remarks: 'PROFILE_NAME', address: 'SERVER_ADDRESS', serverName: 'SNI_DOMAIN', publicKey: 'PUBLIC_KEY', shortId: 'SHORT_ID' },
}

export function missingFields(kind: 'client' | 'server', body: string) {
  const missing = new Set<string>()
  if (!Object.keys(placeholders[kind]).some(token => body.includes(token)) && !body.includes('\\u')) return []
  try {
    JSON.parse(body, (key, value) => {
      const field = templateFields[kind][key]
      if (field && (value === field || (Array.isArray(value) && value.includes(field)))) missing.add(field)
      return value
    })
  } catch { /* The editor reports JSON syntax errors separately. */ }
  return [...missing]
}
