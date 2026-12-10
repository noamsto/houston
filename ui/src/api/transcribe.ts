export type TranscribeResult = { ok: true; text: string } | { ok: false; error: string }

// Above the server's 60 s upstream timeout, so its 504 arrives before this fires.
const CLIP_TIMEOUT_MS = 70000

let enabled: Promise<boolean | null> | null = null

// null means the check itself failed; that answer is never kept.
async function loadEnabled(): Promise<boolean | null> {
  try {
    const res = await fetch('/api/transcribe')
    if (!res.ok) return null
    const body = (await res.json()) as { enabled?: unknown }
    return body.enabled === true
  } catch {
    return null
  }
}

/** Whether the server forwards clips to a transcription endpoint. A server answer is kept for the page; a failed check reads as no and is asked again next time. */
export function fetchTranscribeEnabled(): Promise<boolean> {
  if (!enabled) {
    const asked = loadEnabled()
    enabled = asked
    void asked.then((on) => {
      if (on === null && enabled === asked) enabled = null
    })
  }
  return enabled.then((on) => on === true)
}

export function resetTranscribeEnabledForTest(): void {
  enabled = null
}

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
