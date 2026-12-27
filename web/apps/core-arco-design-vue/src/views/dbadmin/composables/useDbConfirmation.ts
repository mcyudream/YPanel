import type { InjectionKey } from 'vue'

interface Confirmation {
  title: string
  content: string
  danger?: boolean
}

const confirmKey: InjectionKey<(options: Confirmation) => Promise<boolean>> = Symbol('db-confirmation')

export function provideDbConfirmation() {
  const confirmation = shallowRef<Confirmation>()
  let resolveConfirmation: ((accepted: boolean) => void) | undefined

  function settle(accepted: boolean) {
    const resolve = resolveConfirmation
    resolveConfirmation = undefined
    confirmation.value = undefined
    resolve?.(accepted)
  }

  provide(confirmKey, (options) => {
    if (resolveConfirmation) {
      return Promise.resolve(false)
    }
    return new Promise<boolean>((resolve) => {
      resolveConfirmation = resolve
      confirmation.value = options
    })
  })

  onBeforeUnmount(() => settle(false))
  return { confirmation, settle }
}

export function useDbConfirmation() {
  return inject(confirmKey)!
}
