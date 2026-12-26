export interface DragScrollOptions {
  /** Pressing inside a match of this selector does not scroll. */
  ignore?: string
  /** Called when a drag starts, and again once it and its glide have ended. */
  onActive?: (active: boolean) => void
}

const THRESHOLD = 5

/** Scrolls an element by holding the mouse button and dragging, for touchpads without easy scrolling. */
export function dragScroll(node: HTMLElement, options: DragScrollOptions) {
  let current = options
  let pointer: number | null = null
  let dragging = false
  let active = false
  let lastY = 0
  let lastTime = 0
  let velocity = 0
  let remainder = 0
  let frame = 0

  function setActive(value: boolean): void {
    if (active === value) return
    active = value
    current.onActive?.(value)
  }

  // Relative steps, because the pane also moves its own position when older messages load above.
  function scrollBy(delta: number): boolean {
    const before = node.scrollTop
    node.scrollTop = before + delta + remainder
    const moved = node.scrollTop - before
    remainder += delta - moved
    if (Math.abs(remainder) < 1) return true
    remainder = 0
    return false
  }

  function stopGlide(): void {
    if (!frame) return
    cancelAnimationFrame(frame)
    frame = 0
    setActive(false)
  }

  function glide(): void {
    let previous = performance.now()
    const step = (now: number): void => {
      const elapsed = Math.min(40, now - previous)
      previous = now
      velocity *= Math.exp(-elapsed / 260)
      if (Math.abs(velocity) > 0.03 && scrollBy(velocity * elapsed)) {
        frame = requestAnimationFrame(step)
      } else {
        frame = 0
        setActive(false)
      }
    }
    frame = requestAnimationFrame(step)
  }

  function onDown(e: PointerEvent): void {
    stopGlide()
    if (e.button !== 0 || e.pointerType === 'touch') return
    const target = e.target as Element
    if (current.ignore && target.closest(current.ignore)) return
    if (e.clientX >= node.getBoundingClientRect().left + node.clientLeft + node.clientWidth) return
    pointer = e.pointerId
    lastY = e.clientY
    lastTime = e.timeStamp
    velocity = 0
    remainder = 0
  }

  function onMove(e: PointerEvent): void {
    if (e.pointerId !== pointer) return
    if (!(e.buttons & 1)) {
      finish()
      setActive(false)
      return
    }
    const delta = lastY - e.clientY
    if (!dragging) {
      if (Math.abs(delta) < THRESHOLD) return
      dragging = true
      node.setPointerCapture(e.pointerId)
      node.classList.add('drag-scrolling')
      setActive(true)
    }
    const elapsed = Math.max(1, e.timeStamp - lastTime)
    velocity = velocity * 0.7 + (delta / elapsed) * 0.3
    lastY = e.clientY
    lastTime = e.timeStamp
    scrollBy(delta)
  }

  function finish(): void {
    pointer = null
    if (!dragging) return
    dragging = false
    node.classList.remove('drag-scrolling')
    // The release would otherwise click whatever is under the pointer.
    const swallow = (e: MouseEvent): void => {
      e.preventDefault()
      e.stopPropagation()
    }
    window.addEventListener('click', swallow, { capture: true, once: true })
    setTimeout(() => window.removeEventListener('click', swallow, true))
  }

  function onUp(e: PointerEvent): void {
    if (e.pointerId !== pointer) return
    const wasDragging = dragging
    finish()
    if (!wasDragging) return
    const rested = e.timeStamp - lastTime > 60
    if (e.type === 'pointerup' && !rested && !matchMedia('(prefers-reduced-motion: reduce)').matches) glide()
    else setActive(false)
  }

  // Dragging a picture or link would start a file drag instead.
  function onDragStart(e: DragEvent): void {
    if (pointer !== null) e.preventDefault()
  }

  node.addEventListener('pointerdown', onDown)
  node.addEventListener('pointermove', onMove)
  node.addEventListener('pointerup', onUp)
  node.addEventListener('pointercancel', onUp)
  node.addEventListener('dragstart', onDragStart)
  node.addEventListener('wheel', stopGlide, { passive: true })

  return {
    update(next: DragScrollOptions) {
      current = next
    },
    destroy() {
      cancelAnimationFrame(frame)
      node.removeEventListener('pointerdown', onDown)
      node.removeEventListener('pointermove', onMove)
      node.removeEventListener('pointerup', onUp)
      node.removeEventListener('pointercancel', onUp)
      node.removeEventListener('dragstart', onDragStart)
      node.removeEventListener('wheel', stopGlide)
    },
  }
}
