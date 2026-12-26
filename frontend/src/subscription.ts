export type SubscriptionState = {
  running: boolean
  settings: { public_url: string; ip: string; port: number; path: string }
}

export function subscriptionBase({ running, settings }: SubscriptionState, hostname: string) {
  if (!running) return ''
  if (settings.public_url) return settings.public_url.replace(/\/+$/, '')
  const ip = settings.ip === '0.0.0.0' || settings.ip === '::' ? hostname : settings.ip
  const host = ip.includes(':') && !ip.startsWith('[') ? '[' + ip + ']' : ip
  return 'http://' + host + ':' + settings.port + settings.path
}
