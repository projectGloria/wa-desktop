<script lang="ts">
  import { saveOwnSticker } from '../api/wa'
  import { dialogFocus } from '../utils/dialog'
  import {
    MAX_VIDEO_STICKER_SECONDS,
    STICKER_SIZE,
    drawSticker,
    encodeAnimatedSticker,
    encodeSticker,
    fitImage,
    hitsText,
    loadStickerImage,
    loadStickerVideo,
    measureContent,
    sourceDimensions,
    toBase64,
    toImagePoint,
    type Point,
    type StickerDesign,
    type StickerShape,
  } from '../utils/sticker'

  interface Props {
    /** Called once the sticker is saved. */
    onSaved: (id: string, send: boolean) => void
    onClose: () => void
  }

  let { onSaved, onClose }: Props = $props()

  const SHAPES: { id: StickerShape; label: string; hint: string }[] = [
    { id: 'fill', label: 'Fill', hint: 'As big as possible: no empty edges or outline' },
    { id: 'whole', label: 'Whole', hint: 'The entire picture' },
    { id: 'rounded', label: 'Rounded', hint: 'Square with rounded corners' },
    { id: 'circle', label: 'Circle', hint: 'Cropped to a circle' },
    { id: 'cut', label: 'Cut out', hint: 'Draw around the part to keep' },
  ]
  const COLORS = [
    { value: '#ffffff', name: 'White' },
    { value: '#111111', name: 'Black' },
    { value: '#ffd400', name: 'Yellow' },
    { value: '#ff4d4d', name: 'Red' },
    { value: '#2ec4ff', name: 'Blue' },
    { value: '#4ade80', name: 'Green' },
  ]

  let design = $state<StickerDesign>({
    image: null,
    video: null,
    content: null,
    shape: 'whole',
    cut: [],
    x: STICKER_SIZE / 2,
    y: STICKER_SIZE / 2,
    scale: 1,
    turns: 0,
    outline: true,
    text: { value: '', color: '#ffffff', size: 72, x: STICKER_SIZE / 2, y: STICKER_SIZE - 64 },
  })
  let fitScale = $state(1)
  let trace = $state<Point[]>([])
  let canvas = $state<HTMLCanvasElement>()
  let picker: HTMLInputElement
  let busy = $state(false)
  let encodeProgress = $state(0)
  let playing = $state(true)
  let error = $state('')
  let dragOver = $state(false)
  let drag: { kind: 'image' | 'text' | 'cut'; last: Point } | null = null

  let hasMedia = $derived(design.image !== null || design.video !== null)
  let cutting = $derived(hasMedia && design.shape === 'cut' && design.cut.length < 3)
  let ready = $derived(!busy && !cutting && (hasMedia || design.text.value.trim() !== ''))
  let zoom = $derived(design.scale / fitScale)

  function renderCanvas(): void {
    const ctx = canvas?.getContext('2d')
    if (!ctx) return
    drawSticker(ctx, design)
    if (trace.length < 2) return
    ctx.save()
    ctx.lineJoin = ctx.lineCap = 'round'
    for (const [color, width] of [['#111', 7], ['#fff', 3]] as const) {
      ctx.beginPath()
      for (const p of trace) ctx.lineTo(p.x, p.y)
      ctx.strokeStyle = color
      ctx.lineWidth = width
      ctx.stroke()
    }
    ctx.restore()
  }

  $effect(() => {
    renderCanvas()
  })

  // Continuously repaint canvas while a video sticker is playing inside its trim window.
  $effect(() => {
    const vid = design.video
    if (!vid || !playing || busy) return
    const el = vid.element
    if (el.currentTime < vid.start || el.currentTime >= vid.end) {
      el.currentTime = vid.start
    }
    void el.play().catch(() => {})
    let raf = 0
    const tick = () => {
      if (el.currentTime >= vid.end) {
        el.currentTime = vid.start
      }
      renderCanvas()
      raf = requestAnimationFrame(tick)
    }
    raf = requestAnimationFrame(tick)
    return () => {
      cancelAnimationFrame(raf)
      el.pause()
    }
  })

  function releaseMedia(): void {
    design.image?.close()
    design.image = null
    if (design.video) {
      design.video.element.pause()
      URL.revokeObjectURL(design.video.url)
      design.video = null
    }
  }

  $effect(() => () => releaseMedia())

  function refit(): void {
    const fit = fitImage(design)
    design.x = fit.x
    design.y = fit.y
    design.scale = fitScale = fit.scale
  }

  function isVideoFile(file: File): boolean {
    if (file.type.startsWith('video/')) return true
    return /\.(mp4|webm|mov|m4v|mkv|ogv)$/i.test(file.name)
  }

  async function useFile(file: File | null | undefined): Promise<void> {
    if (!file || busy) return
    error = ''
    if (isVideoFile(file)) {
      try {
        const video = await loadStickerVideo(file)
        releaseMedia()
        design.video = video
        design.content = null
        design.cut = []
        design.turns = 0
        design.shape = 'fill'
        design.outline = false
        playing = true
        refit()
      } catch {
        error = 'That video could not be opened. Try an MP4 or WebM clip.'
      }
      return
    }
    try {
      const image = await loadStickerImage(file)
      releaseMedia()
      design.image = image
      design.content = measureContent(image)
      design.cut = []
      design.turns = 0
      refit()
    } catch {
      error = 'That file could not be opened. Try a PNG, JPG, WebP, MP4, or WebM.'
    }
  }

  function setTrimStart(val: number): void {
    if (!design.video) return
    const v = design.video
    const nextStart = Math.max(0, Math.min(val, Math.max(0, v.duration - 0.2)))
    v.start = nextStart
    if (v.end <= nextStart + 0.2) v.end = Math.min(v.duration, nextStart + 0.5)
    if (v.end - v.start > MAX_VIDEO_STICKER_SECONDS) v.end = Math.min(v.duration, v.start + MAX_VIDEO_STICKER_SECONDS)
    v.element.currentTime = v.start
    renderCanvas()
  }

  function setTrimEnd(val: number): void {
    if (!design.video) return
    const v = design.video
    const nextEnd = Math.max(0.2, Math.min(val, v.duration))
    v.end = nextEnd
    if (v.start >= nextEnd - 0.2) v.start = Math.max(0, nextEnd - 0.5)
    if (v.end - v.start > MAX_VIDEO_STICKER_SECONDS) v.start = Math.max(0, v.end - MAX_VIDEO_STICKER_SECONDS)
    v.element.currentTime = v.start
    renderCanvas()
  }

  function formatSec(sec: number): string {
    return `${sec.toFixed(1)}s`
  }

  function setShape(shape: StickerShape): void {
    design.shape = shape
    // The outline takes up room; it can be turned back on.
    if (shape === 'fill') design.outline = false
    // Choosing "Cut out" again starts a new outline.
    design.cut = []
    trace = []
    refit()
  }

  function setZoom(value: number): void {
    const next = fitScale * Math.min(5, Math.max(0.3, value))
    const middle = STICKER_SIZE / 2
    // Zoom around the middle of the sticker.
    design.x = middle + ((design.x - middle) * next) / design.scale
    design.y = middle + ((design.y - middle) * next) / design.scale
    design.scale = next
  }

  function point(e: PointerEvent): Point {
    const rect = canvas!.getBoundingClientRect()
    return {
      x: ((e.clientX - rect.left) / rect.width) * STICKER_SIZE,
      y: ((e.clientY - rect.top) / rect.height) * STICKER_SIZE,
    }
  }

  function handleDown(e: PointerEvent): void {
    if (e.button !== 0 || busy) return
    const p = point(e)
    if (cutting) {
      trace = [p]
      drag = { kind: 'cut', last: p }
    } else if (hitsText(design, p)) {
      drag = { kind: 'text', last: p }
    } else if (hasMedia) {
      drag = { kind: 'image', last: p }
    } else {
      picker.click()
      return
    }
    canvas?.setPointerCapture(e.pointerId)
  }

  function handleMove(e: PointerEvent): void {
    if (!drag) return
    const p = point(e)
    const dx = p.x - drag.last.x
    const dy = p.y - drag.last.y
    if (drag.kind === 'cut') {
      if (Math.hypot(dx, dy) < 3) return
      trace.push(p)
    } else if (drag.kind === 'text') {
      moveText(dx, dy)
    } else {
      design.x += dx
      design.y += dy
    }
    drag.last = p
  }

  function handleUp(): void {
    if (drag?.kind === 'cut') finishCut()
    drag = null
  }

  function moveText(dx: number, dy: number): void {
    const keep = (v: number) => Math.min(STICKER_SIZE, Math.max(0, v))
    design.text.x = keep(design.text.x + dx)
    design.text.y = keep(design.text.y + dy)
  }

  function finishCut(): void {
    const xs = trace.map((p) => p.x)
    const ys = trace.map((p) => p.y)
    const tooSmall =
      trace.length < 8 || Math.max(...xs) - Math.min(...xs) < 30 || Math.max(...ys) - Math.min(...ys) < 30
    if (tooSmall) {
      error = 'Draw all the way around the part you want to keep.'
    } else {
      error = ''
      const dims = sourceDimensions(design)
      const limit = (v: number, half: number) => Math.min(half, Math.max(-half, v))
      design.cut = trace.map((p) => {
        const q = toImagePoint(design, p)
        return dims ? { x: limit(q.x, dims.width / 2), y: limit(q.y, dims.height / 2) } : q
      })
      refit()
    }
    trace = []
  }

  function handleCanvasKey(e: KeyboardEvent): void {
    const step = e.shiftKey ? 40 : 8
    const moves: Record<string, [number, number]> = {
      ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step],
    }
    const move = moves[e.key]
    if (move) {
      e.preventDefault()
      if (hasMedia) {
        design.x += move[0]
        design.y += move[1]
      } else {
        moveText(move[0], move[1])
      }
    } else if ((e.key === 'Enter' || e.key === ' ') && !hasMedia) {
      e.preventDefault()
      picker.click()
    }
  }

  async function save(send: boolean): Promise<void> {
    if (!ready) return
    busy = true
    encodeProgress = 0
    error = ''
    try {
      const blob = design.video
        ? await encodeAnimatedSticker(design, (pct) => (encodeProgress = pct))
        : await encodeSticker(design)
      const id = await saveOwnSticker(await toBase64(blob))
      onSaved(id, send)
    } catch (err) {
      error = err instanceof Error ? err.message : String(err)
    } finally {
      busy = false
      encodeProgress = 0
    }
  }

  function handlePaste(e: ClipboardEvent): void {
    const file = [...(e.clipboardData?.files ?? [])].find((f) => f.type.startsWith('image/') || f.type.startsWith('video/'))
    if (!file) return
    e.preventDefault()
    void useFile(file)
  }
</script>

<svelte:window onpaste={handlePaste} />

<!-- A click outside does not close it: that would throw the sticker away. -->
<div
  class="backdrop"
  role="presentation"
  ondragenter={(e) => e.stopPropagation()}
  ondragleave={(e) => { e.stopPropagation(); dragOver = false }}
  ondragover={(e) => { e.preventDefault(); e.stopPropagation(); dragOver = true }}
  ondrop={(e) => {
    e.preventDefault()
    e.stopPropagation()
    dragOver = false
    void useFile(e.dataTransfer?.files[0])
  }}
>
  <div
    class="modal"
    use:dialogFocus
    role="dialog"
    aria-modal="true"
    aria-label="Create a sticker"
    tabindex="-1"
    onkeydown={(e) => {
      if (e.key !== 'Escape' || e.isComposing) return
      e.preventDefault()
      e.stopPropagation()
      if (!busy) onClose()
    }}
  >
    <header>
      <h3>Create a sticker</h3>
      <button type="button" class="close-btn" aria-label="Close" disabled={busy} onclick={onClose}>✕</button>
    </header>

    <input
      hidden type="file" accept="image/png,image/jpeg,image/webp,image/gif,image/bmp,video/mp4,video/webm,video/quicktime,video/*" bind:this={picker}
      onchange={() => { void useFile(picker.files?.[0]); picker.value = '' }}
    />

    <div class="body">
      <div class="stage" class:drag-over={dragOver}>
        <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions, a11y_no_interactive_element_to_noninteractive_role -->
        <canvas
          bind:this={canvas}
          width={STICKER_SIZE}
          height={STICKER_SIZE}
          tabindex="0"
          role="img"
          aria-label="Sticker preview. Drag or use the arrow keys to move the media."
          class:cutting
          class:movable={hasMedia && !cutting}
          onpointerdown={handleDown}
          onpointermove={handleMove}
          onpointerup={handleUp}
          onpointercancel={handleUp}
          onkeydown={handleCanvasKey}
          onwheel={(e) => {
            if (!hasMedia || cutting) return
            e.preventDefault()
            setZoom(zoom * (e.deltaY < 0 ? 1.08 : 1 / 1.08))
          }}
        ></canvas>
        {#if !hasMedia && !design.text.value.trim()}
          <p class="empty"><strong>Choose a picture or video</strong>or drop or paste one here</p>
        {:else if cutting && trace.length === 0}
          <p class="hint">Draw around the part you want to keep</p>
        {/if}
      </div>

      <div class="tools">
        <button type="button" class="btn" disabled={busy} onclick={() => picker.click()}>
          {hasMedia ? 'Change picture or video…' : 'Choose picture or video…'}
        </button>

        {#if design.video}
          <div class="field">
            <div class="row">
              <span class="label">Clip ({formatSec(design.video.end - design.video.start)} / max {MAX_VIDEO_STICKER_SECONDS}s)</span>
              <button type="button" class="btn small" disabled={busy} onclick={() => (playing = !playing)}>
                {playing ? 'Pause' : 'Play'}
              </button>
            </div>
            <label class="trim-row">
              <span>Start {formatSec(design.video.start)}</span>
              <input type="range" min="0" max={Math.max(0.2, design.video.duration - 0.2)} step="0.1" disabled={busy}
                value={design.video.start} oninput={(e) => setTrimStart(Number(e.currentTarget.value))} />
            </label>
            <label class="trim-row">
              <span>End {formatSec(design.video.end)}</span>
              <input type="range" min="0.2" max={design.video.duration} step="0.1" disabled={busy}
                value={design.video.end} oninput={(e) => setTrimEnd(Number(e.currentTarget.value))} />
            </label>
          </div>
        {/if}

        {#if hasMedia}
          <div class="field">
            <span class="label" id="sticker-shape">Shape</span>
            <div class="segments" role="group" aria-labelledby="sticker-shape">
              {#each SHAPES as shape (shape.id)}
                <button type="button" title={shape.hint} class:selected={design.shape === shape.id} aria-pressed={design.shape === shape.id}
                  disabled={busy} onclick={() => setShape(shape.id)}>{shape.label}</button>
              {/each}
            </div>
            {#if design.shape === 'cut' && !cutting}
              <button type="button" class="link" disabled={busy} onclick={() => setShape('cut')}>Draw the outline again</button>
            {/if}
          </div>

          <div class="field">
            <label class="label" for="sticker-zoom">Zoom</label>
            <div class="row">
              <input id="sticker-zoom" type="range" min="0.3" max="5" step="0.01" disabled={busy || cutting}
                value={zoom} oninput={(e) => setZoom(Number(e.currentTarget.value))} />
              <button type="button" class="btn small" disabled={busy || cutting}
                onclick={() => { design.turns = (design.turns + 1) % 4; refit() }}>Rotate</button>
            </div>
          </div>

          <label class="check">
            <input type="checkbox" checked={design.outline} disabled={busy}
              onchange={(e) => { design.outline = e.currentTarget.checked; if (!cutting) refit() }} />
            White outline
          </label>
        {/if}

        <div class="field">
          <label class="label" for="sticker-text">Text</label>
          <input id="sticker-text" type="text" maxlength="40" placeholder="Add text or emoji" autocomplete="off"
            disabled={busy} bind:value={design.text.value} />
          {#if design.text.value.trim()}
            <div class="row">
              {#each COLORS as color (color.value)}
                <button type="button" class="swatch" class:selected={design.text.color === color.value}
                  style:background={color.value} title={color.name} aria-label="{color.name} text"
                  aria-pressed={design.text.color === color.value} disabled={busy}
                  onclick={() => (design.text.color = color.value)}></button>
              {/each}
              <input type="range" min="32" max="200" aria-label="Text size" disabled={busy} bind:value={design.text.size} />
            </div>
          {/if}
        </div>
      </div>
    </div>

    {#if error}<p class="error" role="alert">{error}</p>{/if}

    <footer>
      <button type="button" class="btn ghost" disabled={busy} onclick={onClose}>Cancel</button>
      <button type="button" class="btn" disabled={!ready} onclick={() => save(false)}>Save</button>
      <button type="button" class="btn primary" disabled={!ready} onclick={() => save(true)}>
        {#if busy}
          {design.video ? `Encoding… ${encodeProgress}%` : 'Saving…'}
        {:else}
          Save and send
        {/if}
      </button>
    </footer>
  </div>
</div>

<style>
  .backdrop {
    position: fixed; inset: var(--titlebar-height) 0 0; z-index: 110; padding: 10px;
    display: flex; align-items: center; justify-content: center; background: rgb(0 0 0 / 58%);
  }
  .modal {
    display: flex; flex-direction: column; width: 100%; max-width: 640px; max-height: 100%; overflow: hidden;
    background: var(--bg-panel); border: 1px solid var(--border-strong); border-radius: var(--radius-md);
    box-shadow: 0 18px 40px rgb(0 0 0 / 50%); outline: none;
  }
  header { display: flex; align-items: center; justify-content: space-between; padding: 12px 16px; border-bottom: 1px solid var(--border-subtle); }
  h3 { margin: 0; font-size: 14.5px; font-weight: 600; color: var(--text-primary); }
  .close-btn { width: 28px; height: 28px; border-radius: 6px; color: var(--text-secondary); }
  .close-btn:hover:not(:disabled) { background: var(--bg-hover); color: var(--text-primary); }
  .body { display: flex; gap: 18px; min-height: 0; padding: 16px; overflow-y: auto; }
  .stage {
    position: relative; flex: none; align-self: flex-start; width: min(320px, calc(100vh - 210px)); aspect-ratio: 1;
    overflow: hidden; border: 1px solid var(--border-strong); border-radius: var(--radius-md);
    background: repeating-conic-gradient(#8b8b8b 0 25%, #a3a3a3 0 50%) 0 0 / 20px 20px;
  }
  .stage.drag-over { border-color: var(--accent); box-shadow: 0 0 0 2px var(--accent); }
  canvas { display: block; width: 100%; height: 100%; cursor: pointer; touch-action: none; }
  canvas.movable { cursor: grab; }
  canvas.movable:active { cursor: grabbing; }
  canvas.cutting { cursor: crosshair; }
  .empty, .hint { position: absolute; margin: 0; pointer-events: none; text-align: center; font-size: 12.5px; }
  .empty {
    inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 4px;
    background: var(--bg-elevated); color: var(--text-secondary);
  }
  .empty strong { font-size: 14px; color: var(--text-primary); }
  .hint { left: 50%; bottom: 10px; width: max-content; padding: 5px 10px; border-radius: 999px; transform: translateX(-50%); background: #111; color: #fff; }
  .tools { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 14px; }
  .field { display: flex; flex-direction: column; gap: 6px; }
  .label { font-size: 12px; font-weight: 600; color: var(--text-secondary); }
  .row { display: flex; align-items: center; gap: 8px; }
  .trim-row { display: flex; align-items: center; gap: 8px; font-size: 11.5px; color: var(--text-secondary); }
  .trim-row span { width: 64px; flex: none; }
  .segments { display: grid; grid-template-columns: repeat(3, 1fr); gap: 4px; }
  .segments button { padding: 6px 4px; border: 1px solid var(--border-subtle); border-radius: var(--radius-sm); font-size: 12.5px; color: var(--text-primary); background: var(--bg-elevated); transition: background-color 120ms ease, border-color 120ms ease; }
  .segments button:hover:not(:disabled) { background: var(--bg-hover); }
  .segments button.selected { border-color: var(--accent); box-shadow: inset 0 0 0 1px var(--accent); font-weight: 600; }
  .link { align-self: flex-start; font-size: 12px; font-weight: 600; color: var(--accent-text); }
  .link:hover { text-decoration: underline; }
  .check { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-primary); }
  input[type='text'] { width: 100%; padding: 8px 10px; border: 1px solid var(--border-strong); border-radius: var(--radius-sm); background: var(--bg-app); color: var(--text-primary); font: inherit; font-size: 13.5px; outline: none; }
  input[type='text']:focus { border-color: var(--accent); }
  input[type='range'] { flex: 1; min-width: 0; accent-color: var(--accent); }
  .swatch { flex: none; width: 22px; height: 22px; border: 1px solid var(--border-strong); border-radius: 50%; }
  .swatch.selected { box-shadow: 0 0 0 2px var(--bg-panel), 0 0 0 4px var(--accent); }
  .btn { padding: 7px 14px; border-radius: var(--radius-sm); font-size: 12.5px; font-weight: 600; color: var(--text-primary); background: var(--bg-elevated); border: 1px solid var(--border-subtle); transition: background-color 120ms ease; }
  .btn.small { padding: 5px 10px; }
  .btn:hover:not(:disabled) { background: var(--bg-hover); }
  .btn.ghost { background: transparent; border-color: transparent; color: var(--text-secondary); }
  .btn.primary { background: var(--accent); border-color: transparent; color: var(--on-accent); }
  .btn.primary:hover:not(:disabled) { background: var(--accent-hover); }
  button:disabled { opacity: 0.45; cursor: default; }
  .error { margin: 0; padding: 0 16px 10px; font-size: 12.5px; color: var(--danger); }
  footer { display: flex; justify-content: flex-end; gap: 8px; padding: 12px 16px; border-top: 1px solid var(--border-subtle); }
</style>
