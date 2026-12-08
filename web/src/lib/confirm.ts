import { reactive, ref } from 'vue'

// One confirmation dialog for the whole console, replacing window.confirm:
//   if (await confirm({ title: 'Delete 3 records?', danger: true })) { ... }
// The dialog itself is rendered once by ConfirmHost in App.vue.

export interface ConfirmOptions {
  title: string
  description?: string
  confirmLabel?: string
  danger?: boolean
}

export const confirmState = reactive<{ open: boolean, options: ConfirmOptions, resolve?: (ok: boolean) => void }>({
  open: false,
  options: { title: '' }
})

export function confirm(options: ConfirmOptions): Promise<boolean> {
  confirmState.resolve?.(false)
  confirmState.options = options
  confirmState.open = true
  return new Promise(resolve => { confirmState.resolve = resolve })
}

export function settleConfirm(ok: boolean) {
  confirmState.open = false
  confirmState.resolve?.(ok)
  confirmState.resolve = undefined
}

/**
 * True while a page shows a floating action bar along the bottom edge, so
 * notifications stack above it instead of covering its buttons.
 */
export const bottomBarOpen = ref(false)
