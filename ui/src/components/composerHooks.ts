import { useCallback, useEffect, useMemo, useRef, useSyncExternalStore } from 'react'
import { useTranscribeEnabled } from '../hooks/useTranscribeEnabled'
import { composerMaxHeight } from './composerMaxHeight'
import { dictation, type DictationHandle } from './dictation'
import type { PreRoll } from '../fleet/preRoll'

// Web Speech API types (not in TS lib by default)
interface SpeechRecognitionEvent extends Event {
  results: SpeechRecognitionResultList
}
interface SpeechRecognitionResultList {
  readonly length: number
  item(index: number): SpeechRecognitionResult
  [index: number]: SpeechRecognitionResult
}
interface SpeechRecognitionResult {
  readonly length: number
  item(index: number): SpeechRecognitionAlternative
  [index: number]: SpeechRecognitionAlternative
  readonly isFinal: boolean
}
interface SpeechRecognitionAlternative {
  readonly transcript: string
  readonly confidence: number
}

type SpeechRecognitionLike = {
  lang: string
  continuous: boolean
  interimResults: boolean
  start: () => void
  stop: () => void
  onresult: ((e: SpeechRecognitionEvent) => void) | null
  onerror: ((e: { error?: string }) => void) | null
  onend: (() => void) | null
}

// Safari (iOS included) only ships the prefixed constructor.
function speechRecognitionCtor(): (new () => SpeechRecognitionLike) | undefined {
  // SAFETY: Web Speech has no TS lib types, so both constructors are read off `window` by name;
  // the cast only names the shape the spec defines, and validates nothing at runtime.
  const w = window as unknown as Record<string, (new () => SpeechRecognitionLike) | undefined>
  return w.SpeechRecognition ?? w.webkitSpeechRecognition
}

/** Minimum hit area of a composer control (px). */
export const COMPOSER_TAP_PX = 44

/** A send closes the on-screen keyboard; on a fine pointer focus stays for the next message. */
export function blurOnTouch(el: HTMLElement | null) {
  if (el && window.matchMedia?.('(pointer: coarse)').matches) el.blur()
}

/** Grows a composer field to its content, up to the shared cap; the CSS max-height holds it to about five lines. */
export function autoGrow(el: HTMLTextAreaElement) {
  el.style.height = 'auto'
  const max = composerMaxHeight(window.visualViewport?.height ?? window.innerHeight)
  el.style.height = Math.min(el.scrollHeight, max) + 'px'
  el.style.overflowY = el.scrollHeight > max ? 'auto' : 'hidden'
}

/** Dictation into the composer. With a server transcription endpoint the mic
 *  records a clip that is transcribed on the second toggle; otherwise the
 *  browser's Web Speech runs as before. The transcript goes to `onTranscript`
 *  and is never sent. `cancel` discards an in-flight recording or result.
 *  The capture itself lives in the module store (`./dictation`), keyed by the
 *  composer draft key, so a run switch or a remounted composer keeps it.
 *  `key` identifies that composer, `label` names its run in the note the shell
 *  shows while this capture is live and no composer on screen holds it.
 *  `onStream` receives a clip's microphone stream once it records; `recorded`
 *  says whether captures are clips at all (Web Speech has no stream).
 *  `onDropped` fires when a clip was too short to transcribe and was discarded. */
export function useVoiceInput(
  onTranscript: (text: string) => void,
  onError: (message: string) => void,
  key: string,
  label?: string,
  onStream?: (stream: MediaStream, preRoll?: PreRoll | null) => void,
  onDropped?: () => void,
) {
  const transcribeEnabled = useTranscribeEnabled()
  // Browsers hide the microphone outside a secure context; undefined (test DOMs) is not a verdict.
  const secure = window.isSecureContext !== false
  const SpeechRecognitionCtor = speechRecognitionCtor()
  const recorded = secure && transcribeEnabled === true && !!navigator.mediaDevices?.getUserMedia && typeof MediaRecorder !== 'undefined'
  const supported = secure && (recorded || !!SpeechRecognitionCtor)
  let unavailable: string | null = null
  if (!supported && transcribeEnabled !== null) {
    if (!secure) unavailable = 'needs https for the microphone'
    else if (transcribeEnabled && typeof MediaRecorder === 'undefined') unavailable = "this browser can't record audio"
    else if (transcribeEnabled) unavailable = 'microphone unavailable in this browser'
    else unavailable = 'voice input is not set up'
  }
  const handlers = useRef({ onTranscript, onError, onStream, onDropped })
  // The store identifies the subscriber that started a capture, not just its key: a second hook on
  // the same key must not receive another's clip.
  const handle = useMemo<DictationHandle>(
    () => ({
      key,
      sink: {
        onTranscript: (text) => handlers.current.onTranscript(text),
        onError: (message) => handlers.current.onError(message),
        onStream: (stream, preRoll) => handlers.current.onStream?.(stream, preRoll),
        onDropped: () => handlers.current.onDropped?.(),
      },
    }),
    [key],
  )
  useEffect(() => {
    handlers.current = { onTranscript, onError, onStream, onDropped }
  })
  useEffect(() => dictation.subscribe(handle), [handle])

  const snapshot = useSyncExternalStore(dictation.subscribeStore, dictation.getSnapshot)
  const listening = snapshot.recording?.key === key
  const transcribing = snapshot.transcribing.includes(key)

  const toggle = useCallback(() => {
    if (listening) {
      dictation.stop(key)
      return
    }
    // A tap during the stop or the transcription would start a second attempt over it.
    if (transcribing) return
    // A Web Speech session started before the server check answered is finished as one.
    dictation.start(handle, { label, capture: recorded ? 'clip' : 'speech' })
  }, [handle, key, label, recorded, listening, transcribing])

  const cancel = useCallback(() => dictation.cancel(key), [key])

  return { supported, unavailable, recorded, listening, transcribing, toggle, cancel }
}
