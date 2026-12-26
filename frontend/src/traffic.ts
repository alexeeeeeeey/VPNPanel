const units = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ', 'ПБ']
const number = new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 })

// Provider plans use decimal units. User quotas and system metrics use powers of 1024.
export const userGB = 1024 ** 3

export function formatBytes(bytes: number, base: 1000 | 1024 = 1024) {
  let index = 0
  while (bytes >= base && index < units.length - 1) {
    bytes /= base
    index++
  }
  return number.format(bytes) + ' ' + units[index]
}
