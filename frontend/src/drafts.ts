import { inject, onScopeDispose, provide, type InjectionKey } from 'vue'
import { useEventListener } from '@vueuse/core'
import { onBeforeRouteLeave } from 'vue-router'
import { useConfirmation } from './confirm'

type HasChanges = () => boolean
const drafts: InjectionKey<Set<HasChanges>> = Symbol('drafts')

export function useDraftGuard(local: HasChanges) {
  const checks = new Set<HasChanges>([local])
  provide(drafts, checks)
  const ask = useConfirmation()
  const changed = () => [...checks].some(check => check())
  onBeforeRouteLeave(() => !changed() || ask('Отбросить несохранённые изменения?', 'Отбросить'))
  useEventListener(window, 'beforeunload', event => {
    if (!changed()) return
    event.preventDefault()
    event.returnValue = true
  })
}

export function useDraft(changed: HasChanges) {
  const checks = inject(drafts)
  checks?.add(changed)
  onScopeDispose(() => checks?.delete(changed))
}
