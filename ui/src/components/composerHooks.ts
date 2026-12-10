import { useCallback, useEffect, useRef, useState } from 'react'
import { transcribeClip } from '../api/transcribe'
import { useTranscribeEnabled } from '../hooks/useTranscribeEnabled'
import { composerMaxHeight } from './composerMaxHeight'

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

// Opus-in-webm where available (Chrome, Firefox); Safari records mp4.
const RECORDING_TYPES = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4']
const MAX_RECORDING_MS = 180_000

type Recording = { recorder: MediaRecorder; stream: MediaStream; timer: ReturnType<typeof setTimeout> }

function stopTracks(stream: MediaStream) {
  stream.getTracks().forEach((t) => t.stop())
}

/** Dictation into the composer. With a server transcription endpoint the mic
 *  records a clip that is transcribed on the second toggle; otherwise the
 *  browser's Web Speech runs as before. The transcript goes to `onTranscript`
 *  and is never sent. `cancel` discards an in-flight recording or result. */
export function useVoiceInput(onTranscript: (text: string) => void, onError: (message: string) => void) {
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
  const [listening, setListening] = useState(false)
  const [transcribing, setTranscribing] = useState(false)
  const recognitionRef = useRef<SpeechRecognitionLike | null>(null)
  const recordingRef = useRef<Recording | null>(null)
  const startingRef = useRef(false)
  // Bumped by cancel and unmount: a start or transcription from an older attempt drops its result.
  const attemptRef = useRef(0)
  const handlers = useRef({ onTranscript, onError })
  useEffect(() => {
    handlers.current = { onTranscript, onError }
  })

  const finishClip = useCallback(async (attempt: number, clip: Blob) => {
    if (clip.size === 0) {
      setTranscribing(false)
      handlers.current.onError('no speech detected')
      return
    }
    const result = await transcribeClip(clip)
    if (attempt !== attemptRef.current) return
    setTranscribing(false)
    if (!result.ok) {
      handlers.current.onError(result.error)
      return
    }
    const text = result.text.trim()
    if (text) handlers.current.onTranscript(text)
    else handlers.current.onError('no speech detected')
  }, [])

  const startRecording = useCallback(async () => {
    const attempt = ++attemptRef.current
    startingRef.current = true
    let stream: MediaStream
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true })
    } catch (e) {
      if (attempt !== attemptRef.current) return
      startingRef.current = false
      handlers.current.onError(
        e instanceof DOMException && e.name === 'NotAllowedError' ? 'microphone permission denied' : 'microphone unavailable',
      )
      return
    }
    if (attempt !== attemptRef.current) {
      stopTracks(stream)
      return
    }
    startingRef.current = false
    try {
      const type = RECORDING_TYPES.find((t) => MediaRecorder.isTypeSupported(t))
      const recorder = new MediaRecorder(stream, type ? { mimeType: type } : undefined)
      const chunks: Blob[] = []
      recorder.ondataavailable = (e) => {
        if (e.data.size > 0) chunks.push(e.data)
      }
      recorder.onstop = () => {
        stopTracks(stream)
        // The recorder can end on its own, e.g. a headset disconnecting.
        const rec = recordingRef.current
        if (rec?.recorder === recorder) {
          clearTimeout(rec.timer)
          recordingRef.current = null
          setListening(false)
        }
        if (attempt !== attemptRef.current) return
        setTranscribing(true)
        void finishClip(attempt, new Blob(chunks, { type: recorder.mimeType || 'audio/webm' }))
      }
      const timer = setTimeout(() => recorder.stop(), MAX_RECORDING_MS)
      recordingRef.current = { recorder, stream, timer }
      recorder.start()
      setListening(true)
    } catch {
      clearTimeout(recordingRef.current?.timer)
      recordingRef.current = null
      stopTracks(stream)
      handlers.current.onError('microphone unavailable')
    }
  }, [finishClip])

  const cancel = useCallback(() => {
    attemptRef.current++
    startingRef.current = false
    const rec = recordingRef.current
    recordingRef.current = null
    if (rec) {
      clearTimeout(rec.timer)
      rec.recorder.stop()
      stopTracks(rec.stream)
    }
    if (recognitionRef.current) {
      // stop() still delivers a final result, which a cancel must discard.
      recognitionRef.current.onresult = null
      recognitionRef.current.onend = null
      recognitionRef.current.onerror = null
      recognitionRef.current.stop()
      recognitionRef.current = null
    }
    setListening(false)
    setTranscribing(false)
  }, [])

  useEffect(() => cancel, [cancel])

  const toggle = useCallback(() => {
    // A Web Speech session started before the server check answered is stopped as one.
    if (recorded && !recognitionRef.current) {
      const rec = recordingRef.current
      if (rec) {
        recordingRef.current = null
        clearTimeout(rec.timer)
        setListening(false)
        // The recorder's stop event is asynchronous; stay busy until finishClip clears this.
        setTranscribing(true)
        rec.recorder.stop()
      } else if (!startingRef.current && !transcribing) {
        void startRecording()
      }
      return
    }
    const SpeechRecognitionCtor = speechRecognitionCtor()
    if (!SpeechRecognitionCtor) return
    if (listening) {
      // The final result arrives after stop(); stay busy until onend so a cancel can still discard it.
      recognitionRef.current?.stop()
      setListening(false)
      setTranscribing(true)
      return
    }
    if (transcribing) return
    const rec = new SpeechRecognitionCtor()
    rec.lang = 'en-US'
    rec.continuous = false
    rec.interimResults = false
    rec.onresult = (e: SpeechRecognitionEvent) => onTranscript(e.results[0]?.[0]?.transcript ?? '')
    const release = () => {
      if (recognitionRef.current === rec) recognitionRef.current = null
    }
    rec.onerror = (e) => {
      release()
      setListening(false)
      setTranscribing(false)
      const code = e.error
      if (code !== 'no-speech' && code !== 'aborted') {
        handlers.current.onError(code === 'not-allowed' || code === 'service-not-allowed' ? 'microphone permission denied' : 'speech recognition failed')
      }
    }
    rec.onend = () => {
      release()
      setListening(false)
      setTranscribing(false)
    }
    recognitionRef.current = rec
    setListening(true)
    rec.start()
  }, [recorded, listening, transcribing, onTranscript, startRecording])

  return { supported, unavailable, listening, transcribing, toggle, cancel }
}
