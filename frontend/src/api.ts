export async function api<T>(path: string, method = 'GET', data?: unknown, target = 'local'): Promise<T> {
  const prefix = target === 'local' ? '/api' : '/api/nodes/' + encodeURIComponent(target)
  const response = await fetch(new URL(prefix.slice(1) + path, document.baseURI), { method, signal: AbortSignal.timeout(15000), headers: { 'Content-Type': 'application/json', 'X-Panel-Request': '1' }, body: data === undefined ? undefined : JSON.stringify(data) })
  const result = await response.json()
  if (!response.ok) throw new Error(result.error || 'Ошибка запроса')
  return result
}
