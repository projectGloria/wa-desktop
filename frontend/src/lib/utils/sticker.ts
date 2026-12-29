import { muxAnimatedWebP, type AnimatedWebPFrame } from './webpMux'

/** Stickers are 512×512 WebP images. WhatsApp keeps static ones under 100 KB and animated ones under 500 KB. */
export const STICKER_SIZE = 512
export const MAX_VIDEO_STICKER_SECONDS = 6
const TARGET_BYTES = 100 * 1024
const ANIMATED_TARGET_BYTES = 490 * 1024
const MAX_SOURCE = 2048
const OUTLINE = 10
const OUTLINE_MARGIN = 14

export type StickerShape = 'fill' | 'whole' | 'rounded' | 'circle' | 'cut'
export type Point = { x: number; y: number }

/** The part of an image that isn't transparent, in pixels from the image's centre. */
export interface ImageContent {
  corners: [Point, Point]
  /** Whether that part is a plain rectangle, like a photo, rather than a cut-out figure. */
  solid: boolean
}

export interface StickerText {
  value: string
  color: string
  size: number
  x: number
  y: number
}

export interface StickerVideo {
  element: HTMLVideoElement
  url: string
  width: number
  height: number
  duration: number
  start: number
  end: number
}

export interface StickerDesign {
  image: ImageBitmap | null
  video: StickerVideo | null
  content: ImageContent | null
  shape: StickerShape
  /** Outline of a cut-out, in image pixels from the image's centre. */
  cut: Point[]
  /** Where the image's centre sits on the sticker. */
  x: number
  y: number
  scale: number
  turns: number
  outline: boolean
  text: StickerText
}

export function sourceDimensions(d: StickerDesign): { width: number; height: number } | null {
  if (d.image) return { width: d.image.width, height: d.image.height }
  if (d.video) return { width: d.video.width, height: d.video.height }
  return null
}

export async function loadStickerVideo(file: Blob): Promise<StickerVideo> {
  const url = URL.createObjectURL(file)
  const element = document.createElement('video')
  element.muted = true
  element.playsInline = true
  element.preload = 'auto'
  element.src = url

  await new Promise<void>((resolve, reject) => {
    const cleanup = () => {
      element.removeEventListener('loadeddata', onReady)
      element.removeEventListener('error', onError)
    }
    const onReady = () => {
      cleanup()
      resolve()
    }
    const onError = () => {
      cleanup()
      URL.revokeObjectURL(url)
      reject(new Error('Could not open video'))
    }
    element.addEventListener('loadeddata', onReady)
    element.addEventListener('error', onError)
    element.load()
  })

  if (!element.videoWidth || !element.videoHeight || !Number.isFinite(element.duration) || element.duration <= 0) {
    URL.revokeObjectURL(url)
    throw new Error('Could not read video dimensions')
  }
  const duration = element.duration
  return {
    element,
    url,
    width: element.videoWidth,
    height: element.videoHeight,
    duration,
    start: 0,
    end: Math.min(duration, MAX_VIDEO_STICKER_SECONDS),
  }
}

export async function loadStickerImage(file: Blob): Promise<ImageBitmap> {
  const full = await createImageBitmap(file)
  const longest = Math.max(full.width, full.height)
  if (longest <= MAX_SOURCE) return full
  const ratio = MAX_SOURCE / longest
  const small = await createImageBitmap(full, {
    resizeWidth: Math.max(1, Math.round(full.width * ratio)),
    resizeHeight: Math.max(1, Math.round(full.height * ratio)),
    resizeQuality: 'high',
  })
  full.close()
  return small
}

export function measureContent(image: ImageBitmap): ImageContent {
  const { width, height } = image
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const whole: ImageContent = {
    corners: [{ x: -width / 2, y: -height / 2 }, { x: width / 2, y: height / 2 }],
    solid: true,
  }
  const ctx = canvas.getContext('2d', { willReadFrequently: true })
  if (!ctx) return whole
  ctx.drawImage(image, 0, 0)
  const { data } = ctx.getImageData(0, 0, width, height)
  let [left, top, right, bottom, opaque] = [width, height, -1, -1, 0]
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const alpha = data[(y * width + x) * 4 + 3]
      // Fainter pixels are leftovers nobody can see.
      if (alpha <= 8) continue
      if (alpha > 247) opaque++
      if (x < left) left = x
      if (x > right) right = x
      if (y < top) top = y
      if (y > bottom) bottom = y
    }
  }
  if (right < 0) return whole
  return {
    corners: [
      { x: left - width / 2, y: top - height / 2 },
      { x: right + 1 - width / 2, y: bottom + 1 - height / 2 },
    ],
    solid: opaque >= (right - left + 1) * (bottom - top + 1) * 0.98,
  }
}

/** Space kept free around the picture. "Fill" leaves only what the outline itself needs. */
function marginOf(d: StickerDesign): number {
  if (!d.outline) return 0
  return d.shape === 'fill' ? OUTLINE : OUTLINE_MARGIN
}

function rotate(p: Point, turns: number): Point {
  const t = ((turns % 4) + 4) % 4
  if (t === 1) return { x: -p.y, y: p.x }
  if (t === 2) return { x: -p.x, y: -p.y }
  if (t === 3) return { x: p.y, y: -p.x }
  return p
}

export function toImagePoint(d: StickerDesign, p: Point): Point {
  return rotate({ x: (p.x - d.x) / d.scale, y: (p.y - d.y) / d.scale }, -d.turns)
}

/** Position and size that fit the image or video, or the part cut out of it, to the sticker. */
export function fitImage(d: StickerDesign): Pick<StickerDesign, 'x' | 'y' | 'scale'> {
  const middle = STICKER_SIZE / 2
  const dims = sourceDimensions(d)
  if (!dims) return { x: middle, y: middle, scale: 1 }
  const room = STICKER_SIZE - marginOf(d) * 2
  const corners =
    d.shape === 'cut' && d.cut.length > 2
      ? d.cut
      : d.shape === 'fill' && d.content
        ? d.content.corners
        : [
          { x: -dims.width / 2, y: -dims.height / 2 },
          { x: dims.width / 2, y: dims.height / 2 },
        ]
  const turned = corners.map((p) => rotate(p, d.turns))
  const xs = turned.map((p) => p.x)
  const ys = turned.map((p) => p.y)
  const [left, right, top, bottom] = [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)]
  const width = Math.max(1, right - left)
  const height = Math.max(1, bottom - top)
  // Filling the square crops a photo or video, but must not cut pieces off a figure or logo.
  const fills = d.shape === 'rounded' || d.shape === 'circle' || (d.shape === 'fill' && (d.content?.solid ?? true))
  const scale = fills ? room / Math.min(width, height) : room / Math.max(width, height)
  return { x: middle - ((left + right) / 2) * scale, y: middle - ((top + bottom) / 2) * scale, scale }
}

function newLayer(): [HTMLCanvasElement, CanvasRenderingContext2D] {
  const canvas = document.createElement('canvas')
  canvas.width = canvas.height = STICKER_SIZE
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Drawing is not available')
  return [canvas, ctx]
}

function drawImageLayer(ctx: CanvasRenderingContext2D, d: StickerDesign): void {
  const source: CanvasImageSource | null = d.image ?? d.video?.element ?? null
  const dims = sourceDimensions(d)
  if (!source || !dims) return
  const margin = marginOf(d)
  const room = STICKER_SIZE - margin * 2
  ctx.save()
  if (d.shape === 'circle' || d.shape === 'rounded' || d.shape === 'fill') {
    ctx.beginPath()
    if (d.shape === 'circle') ctx.arc(STICKER_SIZE / 2, STICKER_SIZE / 2, room / 2, 0, Math.PI * 2)
    else ctx.roundRect(margin, margin, room, room, d.shape === 'fill' ? 0 : 72)
    ctx.clip()
  }
  ctx.translate(d.x, d.y)
  ctx.scale(d.scale, d.scale)
  ctx.rotate((d.turns * Math.PI) / 2)
  if (d.shape === 'cut' && d.cut.length > 2) {
    ctx.beginPath()
    for (const p of d.cut) ctx.lineTo(p.x, p.y)
    ctx.closePath()
    ctx.clip()
  }
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(source, -dims.width / 2, -dims.height / 2, dims.width, dims.height)
  ctx.restore()
}

function textFont(size: number): string {
  return `800 ${size}px "Segoe UI", "Segoe UI Emoji", sans-serif`
}

/** The text's box on the sticker. Long text shrinks to fit. */
function layoutText(ctx: CanvasRenderingContext2D, t: StickerText): { size: number; width: number; x: number; y: number } {
  ctx.font = textFont(t.size)
  const natural = ctx.measureText(t.value).width
  const size = Math.min(t.size, (t.size * (STICKER_SIZE - 40)) / Math.max(1, natural))
  const width = (natural * size) / t.size
  const clamp = (v: number, half: number) => Math.min(STICKER_SIZE - half, Math.max(half, v))
  return { size, width, x: clamp(t.x, width / 2 + 12), y: clamp(t.y, size * 0.65) }
}

export function hitsText(d: StickerDesign, p: Point): boolean {
  if (!d.text.value.trim()) return false
  const box = layoutText(newLayer()[1], d.text)
  return Math.abs(p.x - box.x) <= box.width / 2 + 12 && Math.abs(p.y - box.y) <= box.size * 0.65
}

export function drawSticker(ctx: CanvasRenderingContext2D, d: StickerDesign): void {
  ctx.clearRect(0, 0, STICKER_SIZE, STICKER_SIZE)
  if (d.image || d.video) {
    const [layer, layerCtx] = newLayer()
    drawImageLayer(layerCtx, d)
    if (d.outline) {
      const [shadow, shadowCtx] = newLayer()
      shadowCtx.drawImage(layer, 0, 0)
      shadowCtx.globalCompositeOperation = 'source-in'
      shadowCtx.fillStyle = '#fff'
      shadowCtx.fillRect(0, 0, STICKER_SIZE, STICKER_SIZE)
      for (let i = 0; i < 32; i++) {
        const angle = (i / 32) * Math.PI * 2
        ctx.drawImage(shadow, Math.cos(angle) * OUTLINE, Math.sin(angle) * OUTLINE)
      }
    }
    ctx.drawImage(layer, 0, 0)
  }
  if (d.text.value.trim()) {
    const box = layoutText(ctx, d.text)
    ctx.save()
    ctx.font = textFont(box.size)
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.lineJoin = 'round'
    ctx.lineWidth = box.size * 0.2
    ctx.strokeStyle = d.text.color === '#111111' ? '#ffffff' : '#111111'
    ctx.fillStyle = d.text.color
    ctx.strokeText(d.text.value, box.x, box.y)
    ctx.fillText(d.text.value, box.x, box.y)
    ctx.restore()
  }
}

function toWebP(canvas: HTMLCanvasElement, quality: number): Promise<Blob> {
  return new Promise((resolve, reject) => {
    canvas.toBlob(
      (blob) => (blob?.type === 'image/webp' ? resolve(blob) : reject(new Error('Could not create the sticker image'))),
      'image/webp',
      quality,
    )
  })
}

/** Saves at the highest quality that fits WhatsApp's size limit, without any loss when possible. */
export async function encodeSticker(d: StickerDesign): Promise<Blob> {
  const [canvas, ctx] = newLayer()
  drawSticker(ctx, d)
  // Browsers write lossless WebP at exactly 1.
  const lossless = await toWebP(canvas, 1)
  if (lossless.size <= TARGET_BYTES) return lossless
  let low = 0.1
  let high = 0.99
  let best = await toWebP(canvas, high)
  if (best.size <= TARGET_BYTES) return best
  best = await toWebP(canvas, low)
  for (let i = 0; i < 7; i++) {
    const quality = (low + high) / 2
    const blob = await toWebP(canvas, quality)
    if (blob.size <= TARGET_BYTES) {
      low = quality
      best = blob
    } else {
      high = quality
    }
  }
  return best
}

function seekVideo(video: HTMLVideoElement, time: number): Promise<void> {
  return new Promise((resolve) => {
    const target = Math.max(0, Math.min(video.duration, time))
    if (Math.abs(video.currentTime - target) < 0.005) {
      resolve()
      return
    }
    const onSeeked = () => {
      video.removeEventListener('seeked', onSeeked)
      resolve()
    }
    video.addEventListener('seeked', onSeeked)
    video.currentTime = target
  })
}

/**
 * Encodes the video trim range of a StickerDesign into an animated WebP under WhatsApp's 500 KB limit.
 */
export async function encodeAnimatedSticker(
  d: StickerDesign,
  onProgress?: (percent: number) => void,
): Promise<Blob> {
  const vid = d.video
  if (!vid) return encodeSticker(d)
  vid.element.pause()

  const start = Math.max(0, Math.min(vid.duration, vid.start))
  const end = Math.max(start + 0.2, Math.min(vid.duration, Math.min(start + MAX_VIDEO_STICKER_SECONDS, vid.end)))
  const span = Math.max(0.2, end - start)

  const [canvas, ctx] = newLayer()
  const presets: { fps: number; quality: number }[] = [
    { fps: 12, quality: 0.72 },
    { fps: 10, quality: 0.55 },
    { fps: 8, quality: 0.4 },
    { fps: 6, quality: 0.28 },
  ]

  let bestBytes: Uint8Array | null = null
  for (let p = 0; p < presets.length; p++) {
    const { fps, quality } = presets[p]
    const frameCount = Math.max(2, Math.min(72, Math.round(span * fps)))
    const frameDurationMs = Math.max(40, Math.round((span * 1000) / frameCount))
    const frames: AnimatedWebPFrame[] = []

    for (let i = 0; i < frameCount; i++) {
      const t = start + (i / frameCount) * span
      await seekVideo(vid.element, t)
      drawSticker(ctx, d)
      const blob = await toWebP(canvas, quality)
      frames.push({ webp: new Uint8Array(await blob.arrayBuffer()), durationMs: frameDurationMs })
      if (p === 0) {
        onProgress?.(Math.min(95, Math.round(((i + 1) / frameCount) * 90)))
      }
    }

    const muxed = muxAnimatedWebP(STICKER_SIZE, STICKER_SIZE, frames, 0)
    bestBytes = muxed
    if (muxed.byteLength <= ANIMATED_TARGET_BYTES) {
      onProgress?.(100)
      return new Blob([muxed.buffer as ArrayBuffer], { type: 'image/webp' })
    }
    onProgress?.(Math.min(98, 90 + p * 3))
  }

  if (!bestBytes) throw new Error('Could not encode animated sticker')
  onProgress?.(100)
  return new Blob([bestBytes.buffer as ArrayBuffer], { type: 'image/webp' })
}

export async function toBase64(blob: Blob): Promise<string> {
  const bytes = new Uint8Array(await blob.arrayBuffer())
  let binary = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  }
  return btoa(binary)
}
