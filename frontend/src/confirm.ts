import { useConfirm } from 'primevue/useconfirm'

export function useConfirmation() {
  const confirm = useConfirm()
  return (message: string, action = 'Подтвердить') => new Promise<boolean>(resolve => {
    confirm.require({
      header: 'Подтверждение', message, defaultFocus: 'reject',
      acceptProps: { label: action, severity: 'danger' },
      rejectProps: { label: 'Отмена', severity: 'secondary' },
      accept: () => resolve(true),
      reject: () => resolve(false),
      onHide: () => resolve(false),
    })
  })
}
