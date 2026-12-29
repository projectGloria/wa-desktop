/**
 * Pure-TypeScript Animated WebP muxer.
 * Takes single-frame WebP blobs (as produced by canvas.toBlob('image/webp', q))
 * and packs them into a spec-compliant RIFF/WEBP/VP8X/ANIM/ANMF container.
 */

export interface AnimatedWebPFrame {
  webp: Uint8Array
  durationMs: number
}

interface ParsedWebPFrame {
  chunks: Uint8Array[]
  hasAlpha: boolean
}

function readFourCC(buf: Uint8Array, offset: number): string {
  return String.fromCharCode(buf[offset], buf[offset + 1], buf[offset + 2], buf[offset + 3])
}

function readU32LE(buf: Uint8Array, offset: number): number {
  return (buf[offset] | (buf[offset + 1] << 8) | (buf[offset + 2] << 16) | (buf[offset + 3] << 24)) >>> 0
}

function writeFourCC(buf: Uint8Array, offset: number, fourcc: string): void {
  buf[offset] = fourcc.charCodeAt(0)
  buf[offset + 1] = fourcc.charCodeAt(1)
  buf[offset + 2] = fourcc.charCodeAt(2)
  buf[offset + 3] = fourcc.charCodeAt(3)
}

function writeU16LE(buf: Uint8Array, offset: number, val: number): void {
  buf[offset] = val & 0xff
  buf[offset + 1] = (val >> 8) & 0xff
}

function writeU24LE(buf: Uint8Array, offset: number, val: number): void {
  buf[offset] = val & 0xff
  buf[offset + 1] = (val >> 8) & 0xff
  buf[offset + 2] = (val >> 16) & 0xff
}

function writeU32LE(buf: Uint8Array, offset: number, val: number): void {
  buf[offset] = val & 0xff
  buf[offset + 1] = (val >> 8) & 0xff
  buf[offset + 2] = (val >> 16) & 0xff
  buf[offset + 3] = (val >>> 24) & 0xff
}

function extractFrameChunks(webp: Uint8Array): ParsedWebPFrame {
  if (webp.length < 12 || readFourCC(webp, 0) !== 'RIFF' || readFourCC(webp, 8) !== 'WEBP') {
    throw new Error('Invalid WebP frame')
  }
  const chunks: Uint8Array[] = []
  let hasAlpha = false
  let offset = 12
  while (offset + 8 <= webp.length) {
    const fourcc = readFourCC(webp, offset)
    const size = readU32LE(webp, offset + 4)
    const padded = size + (size & 1)
    if (offset + 8 + size > webp.length) break
    const end = Math.min(webp.length, offset + 8 + padded)
    if (fourcc === 'ALPH') {
      hasAlpha = true
      chunks.push(webp.subarray(offset, end))
    } else if (fourcc === 'VP8 ') {
      chunks.push(webp.subarray(offset, end))
    } else if (fourcc === 'VP8L') {
      // VP8L bitstream byte 4 bit 4 (0x10) indicates alpha is used.
      if (offset + 13 <= webp.length && (webp[offset + 12] & 0x10) !== 0) {
        hasAlpha = true
      }
      chunks.push(webp.subarray(offset, end))
    }
    offset += 8 + padded
  }
  if (chunks.length === 0) {
    throw new Error('WebP frame contains no image data')
  }
  return { chunks, hasAlpha }
}

/**
 * Muxes single-frame WebP buffers into a looping animated WebP of width × height.
 */
export function muxAnimatedWebP(
  width: number,
  height: number,
  frames: AnimatedWebPFrame[],
  loopCount = 0,
): Uint8Array {
  if (frames.length === 0) {
    throw new Error('At least one frame is required')
  }

  const parsed = frames.map((f) => ({
    ...extractFrameChunks(f.webp),
    durationMs: Math.max(10, Math.min(0xffffff, Math.round(f.durationMs))),
  }))
  const hasAlpha = parsed.some((p) => p.hasAlpha)

  // Calculate total payload size after "RIFF" + uint32(fileSize).
  // "WEBP" (4) + VP8X (8+10) + ANIM (8+6) + each ANMF (8 + 16 + frameDataLen + pad)
  let totalSize = 4 + 18 + 14
  const anmfSizes: number[] = []
  for (const frame of parsed) {
    let payloadLen = 16
    for (const c of frame.chunks) {
      payloadLen += c.length
      if (c.length & 1) payloadLen += 1
    }
    anmfSizes.push(payloadLen)
    totalSize += 8 + payloadLen + (payloadLen & 1)
  }

  const out = new Uint8Array(8 + totalSize)
  writeFourCC(out, 0, 'RIFF')
  writeU32LE(out, 4, totalSize)
  writeFourCC(out, 8, 'WEBP')

  let pos = 12
  // VP8X chunk: flags (animation 0x02 | optional alpha 0x10), reserved 3 bytes, width-1 (24b), height-1 (24b)
  writeFourCC(out, pos, 'VP8X')
  writeU32LE(out, pos + 4, 10)
  out[pos + 8] = 0x02 | (hasAlpha ? 0x10 : 0)
  out[pos + 9] = 0
  out[pos + 10] = 0
  out[pos + 11] = 0
  writeU24LE(out, pos + 12, width - 1)
  writeU24LE(out, pos + 15, height - 1)
  pos += 18

  // ANIM chunk: BGRA background (transparent = 0,0,0,0) + loopCount (0 = infinite)
  writeFourCC(out, pos, 'ANIM')
  writeU32LE(out, pos + 4, 6)
  writeU32LE(out, pos + 8, 0)
  writeU16LE(out, pos + 12, loopCount)
  pos += 14

  // ANMF chunks
  for (let i = 0; i < parsed.length; i++) {
    const frame = parsed[i]
    const payloadLen = anmfSizes[i]
    writeFourCC(out, pos, 'ANMF')
    writeU32LE(out, pos + 4, payloadLen)
    pos += 8
    // Frame X/2 (24b), Frame Y/2 (24b), Width-1 (24b), Height-1 (24b), Duration (24b), Flags (8b)
    writeU24LE(out, pos, 0)
    writeU24LE(out, pos + 3, 0)
    writeU24LE(out, pos + 6, width - 1)
    writeU24LE(out, pos + 9, height - 1)
    writeU24LE(out, pos + 12, frame.durationMs)
    // bit 0 = dispose to background (1), bit 1 = do not blend (1) => 0x03
    out[pos + 15] = 0x03
    pos += 16

    for (const c of frame.chunks) {
      out.set(c, pos)
      pos += c.length
      if (c.length & 1) {
        out[pos] = 0
        pos += 1
      }
    }
    if (payloadLen & 1) {
      out[pos] = 0
      pos += 1
    }
  }

  return out
}
