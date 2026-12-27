export type QuotaSettings = {
  limit_bytes: number
  direction: 'both' | 'rx' | 'tx'
  interface: string
  reset_day: number
  used_bytes?: number
}

export type ProviderQuota = QuotaSettings & {
  used_bytes: number
  blocked: boolean
  error?: string
  interfaces: string[]
  since: number
  managed: boolean
}

export const xrayStates: Record<string, string> = {
  disabled: 'Выключен',
  starting: 'Запускается',
  running: 'Работает',
  waiting: 'Ожидает конфигурацию',
  unassigned: 'Нет конфига',
  error: 'Ошибка',
  not_configured: 'Не подключён',
  quota_exceeded: 'Остановлен по лимиту провайдера',
}
