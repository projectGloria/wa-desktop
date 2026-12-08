declare module 'opus-recorder' {
  export default class Recorder {
    constructor(config: { encoderPath: string; encoderApplication: number; encoderBitRate: number; sourceNode: MediaStreamAudioSourceNode })
    ondataavailable: (bytes: Uint8Array<ArrayBuffer>) => void
    start(): Promise<void>
    encodedSamplePosition: number
    pause(): Promise<void>
    resume(): void
    stop(): Promise<void>
    close(): Promise<void>
  }
}
