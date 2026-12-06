export type TranscribeResult = { ok: true; text: string } | { ok: false; error: string }

// Above the server's 60 s upstream timeout, so its 504 arrives before this fires.
const CLIP_TIMEOUT_MS = 70000

let enabled: Promise<boolean> | null = null

async function loadEnabled(): Promise<boolean> {
  try {
    const res = await fetch('/api/transcribe')
    if (!res.ok) return false
    const body = (await res.json()) as { enabled?: unknown }
    return body.enabled === true
  } catch {
    return false
  }
}

/** Whether the server forwards clips to a transcription endpoint. Asked once; any failure means no. */
export function fetchTranscribeEnabled(): Promise<boolean> {
  enabled ??= loadEnabled()
  return enabled
}

export function resetTranscribeEnabledForTest(): void {
  enabled = null
}

/** The transcript lands in the composer; nothing here sends it anywhere else. */
export async function transcribeClip(clip: Blob): Promise<TranscribeResult> {
  try {
    const res = await fetch('/api/transcribe', {
      method: 'POST',
      headers: { 'Content-Type': clip.type },
      body: clip,
      signal: AbortSignal.timeout(CLIP_TIMEOUT_MS),
    })
    if (!res.ok) {
      const message = (await res.text()).trim()
      return { ok: false, error: message || `transcription failed: HTTP ${res.status}` }
    }
    const body = (await res.json()) as { text?: unknown }
    return { ok: true, text: typeof body.text === 'string' ? body.text : '' }
  } catch (e) {
    return { ok: false, error: e instanceof DOMException && e.name === 'TimeoutError' ? 'transcription timed out' : 'offline' }
  }
}
