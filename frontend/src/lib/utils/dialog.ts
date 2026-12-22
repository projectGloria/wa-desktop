const FOCUSABLE = 'button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), a[href]'

/** Keeps keyboard focus inside an open dialog and gives it back when the dialog closes. */
export function dialogFocus(node: HTMLElement): { destroy(): void } {
  const previous = document.activeElement as HTMLElement | null
  node.tabIndex = -1
  node.focus()

  function onKeydown(e: KeyboardEvent): void {
    if (e.key !== 'Tab') return
    const items = [...node.querySelectorAll<HTMLElement>(FOCUSABLE)]
    if (items.length === 0) return
    const first = items[0]
    const last = items[items.length - 1]
    const active = document.activeElement
    if (e.shiftKey && (active === first || active === node)) {
      e.preventDefault()
      last.focus()
    } else if (!e.shiftKey && active === last) {
      e.preventDefault()
      first.focus()
    }
  }

  node.addEventListener('keydown', onKeydown)
  return {
    destroy() {
      node.removeEventListener('keydown', onKeydown)
      if (previous?.isConnected) previous.focus()
    },
  }
}
