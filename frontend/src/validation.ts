const encoder = new TextEncoder()
const nameLimit = 120
export const requestLimit = 2 * 1024 * 1024

export function nameTooLong(value: string) {
  return encoder.encode(value.trim()).length > nameLimit
}

export function fitName(value: string, suffix = '') {
  let result = ''
  let available = nameLimit - encoder.encode(suffix).length
  for (const char of value) {
    available -= encoder.encode(char).length
    if (available < 0) break
    result += char
  }
  return result + suffix
}

export function encodeRequest(data: unknown) {
  const json = JSON.stringify(data)
  if (encoder.encode(json).length > requestLimit) {
    throw new Error('Размер запроса с учётом экранирования JSON превышает 2 МиБ')
  }
  return json
}
