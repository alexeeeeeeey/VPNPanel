import { encodeRequest } from './validation'

async function request(path: string, method = 'GET', data?: unknown, target = 'local'): Promise<Response> {
  const prefix = target === 'local' ? '/api' : '/api/nodes/' + encodeURIComponent(target)
  const response = await fetch(new URL(prefix.slice(1) + path, document.baseURI), { method, signal: AbortSignal.timeout(15000), headers: { 'Content-Type': 'application/json', 'X-Panel-Request': '1' }, body: data === undefined ? undefined : encodeRequest(data) })
  if (!response.ok) {
    const problem = await response.json().catch(() => null)
    throw new Error(problem?.error || 'Ошибка запроса ' + response.status)
  }
  return response
}

export async function api<T>(path: string, method = 'GET', data?: unknown, target = 'local'): Promise<T> {
  return (await request(path, method, data, target)).json()
}

export async function renderConfig(data: unknown, target: string) {
  return (await request('/render', 'POST', data, target)).text()
}
