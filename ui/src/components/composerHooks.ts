import { useCallback, useEffect, useMemo, useRef, useSyncExternalStore } from 'react'
import { useTranscribeEnabled } from '../hooks/useTranscribeEnabled'
import { composerMaxHeight } from './composerMaxHeight'
import { dictation, type DictationHandle } from './dictation'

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
// SAFETY: Web Speech has no TS lib types, so both constructors are read off `window` by name;
// the cast only names the shape the spec defines, it does not validate anything at runtime.
function speechRecognitionCtor(): (new () => SpeechRecognitionLike) | undefined {
  const w = window as unknown as Record<string, (new () => SpeechRecognitionLike) | undefined>
  return w.SpeechRecognition ?? w.webkitSpeechRecognition
}

/** Minimum hit area of a composer control (px). */
export const COMPOSER_TAP_PX = 44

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
 *  `key` identifies that composer, `label` names its run in the note another
 *  composer shows while this one records. */
export function useVoiceInput(
  onTranscript: (text: string) => void,
  onError: (message: string) => void,
  key: string,
  label?: string,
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
  const handlers = useRef({ onTranscript, onError })
  // The store identifies the subscriber that started a capture, not just its key: ChatTab mounts a
  // second hook for the same composer key (useVoiceTalk), and only that handle may receive its clip.
  const handle = useMemo<DictationHandle>(
    () => ({
      key,
      sink: {
        onTranscript: (text) => handlers.current.onTranscript(text),
        onError: (message) => handlers.current.onError(message),
      },
    }),
    [key],
  )
  useEffect(() => {
    handlers.current = { onTranscript, onError }
  })
  useEffect(() => dictation.subscribe(handle), [handle])

  const snapshot = useSyncExternalStore(dictation.subscribeStore, dictation.getSnapshot)
  const listening = snapshot.recording?.key === key
  const transcribing = snapshot.transcribing.includes(key)
  const live = snapshot.recording
  // Another composer's capture, so this one can say which run is recording and stop it.
  const elsewhere = live && live.key !== key ? { key: live.key, label: live.label, stop: () => dictation.stop(live.key) } : null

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

  return { supported, unavailable, listening, transcribing, toggle, cancel, elsewhere }
}
