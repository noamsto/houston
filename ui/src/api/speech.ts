/** The narrator voice's grammatical gender (Hebrew needs it). */
export type VoiceGender = 'f' | 'm'

export type SpeechPart = { ok: true; blob: Blob; parts: number; truncated: boolean; text?: string } | { ok: false; error: string }

export interface SpeechPartMeta {
  parts: number
  truncated: boolean
}

// Above the server's 60 s upstream timeout, so its 504 arrives before this fires.
const PART_TIMEOUT_MS = 70000

// Longer bodies are not the server's short reason text.
const MAX_ERROR_CHARS = 200

type SpeechInfo = { enabled: boolean; gender: VoiceGender | null }

let info: Promise<SpeechInfo> | null = null

async function loadInfo(): Promise<SpeechInfo> {
  try {
    const res = await fetch('/api/speech')
    if (!res.ok) return { enabled: false, gender: null }
    const body = (await res.json()) as { enabled?: unknown; voice_gender?: unknown }
    return { enabled: body.enabled === true, gender: body.voice_gender === 'f' || body.voice_gender === 'm' ? body.voice_gender : null }
  } catch {
    return { enabled: false, gender: null }
  }
}

/** Whether the server can narrate chat messages, and the gender its voice speaks
 *  in. Asked once; any failure means no. */
export function fetchSpeechInfo(): Promise<SpeechInfo> {
  info ??= loadInfo()
  return info
}

/** Whether the server can narrate chat messages. Asked once; any failure means no. */
export function fetchSpeechEnabled(): Promise<boolean> {
  return fetchSpeechInfo().then((i) => i.enabled)
}

/** The speaking voice's grammatical gender, or null when unknown. */
export async function fetchVoiceGender(): Promise<VoiceGender | null> {
  return (await fetchSpeechInfo()).gender
}

export function resetSpeechEnabledForTest(): void {
  info = null
}

function partCount(header: string | null): number {
  const n = Number(header)
  return Number.isInteger(n) && n >= 1 ? n : 1
}

/** The part's words, percent-encoded by the server; absent when it sent none. */
function spokenText(header: string | null): string | undefined {
  if (!header) return undefined
  try {
    return decodeURIComponent(header)
  } catch {
    return undefined
  }
}

/** One spoken part of an assistant message; `parts` is the count the server reported for this response. */
export async function fetchSpeechPart(
  runId: string,
  epoch: string,
  seq: number,
  part: number,
  signal?: AbortSignal,
  onMeta?: (meta: SpeechPartMeta) => void,
): Promise<SpeechPart> {
  const ctl = new AbortController()
  const abort = () => ctl.abort()
  const timer = setTimeout(abort, PART_TIMEOUT_MS)
  if (signal?.aborted) abort()
  signal?.addEventListener('abort', abort)
  try {
    const url = `/api/runs/${encodeURIComponent(runId)}/chat/speech?epoch=${encodeURIComponent(epoch)}&seq=${seq}&part=${part}`
    const res = await fetch(url, { signal: ctl.signal })
    if (!res.ok) {
      const plain = res.headers.get('Content-Type')?.startsWith('text/plain') ?? false
      const message = plain ? (await res.text()).trim() : ''
      return { ok: false, error: message && message.length <= MAX_ERROR_CHARS ? message : `narration failed (HTTP ${res.status})` }
    }
    const parts = partCount(res.headers.get('X-Houston-Speech-Parts'))
    const truncated = res.headers.get('X-Houston-Speech-Truncated') === '1'
    onMeta?.({ parts, truncated })
    const text = spokenText(res.headers.get('X-Houston-Speech-Text'))
    return { ok: true, blob: await res.blob(), parts, truncated, ...(text !== undefined && { text }) }
  } catch {
    return { ok: false, error: 'narration unavailable' }
  } finally {
    clearTimeout(timer)
    signal?.removeEventListener('abort', abort)
  }
}
