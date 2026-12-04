declare module 'opus-recorder' {
  export default class Recorder {
    constructor(config: { encoderPath: string; encoderApplication: number; encoderBitRate: number })
    ondataavailable: (bytes: Uint8Array<ArrayBuffer>) => void
    start(): Promise<void>
    stop(): void
    close(): void
  }
}
