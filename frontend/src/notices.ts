import { useToast } from 'primevue/usetoast'

const pending = new Set<string>()

export function useNotify() {
  const toast = useToast()
  return (text: string, error = false) => {
    if (!text || pending.has(text)) return
    const life = error ? 5000 : 3000
    pending.add(text)
    toast.add({ severity: error ? 'error' : 'success', summary: text, life })
    setTimeout(() => pending.delete(text), life)
  }
}
