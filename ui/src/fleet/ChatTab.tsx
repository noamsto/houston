import { Fragment, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { Run } from '../api/runs'
import { fetchTool } from '../api/chat'
import type { ChatToolDetail } from '../api/chat'
import { fetchPendingInput, sendImages, sendKey, sendNow, sendText, type SendOpts } from '../api/terminal'
import type { TerminalAddress } from '../api/terminal'
import { AttachButton, DropOverlay, SendButton, TranscribingPanel, VoiceButton } from '../components/ComposerControls'
import { COMPOSER_TAP_PX, autoGrow, blurOnTouch, useVoiceInput } from '../components/composerHooks'
import { QuickCommands } from '../components/QuickCommands'
import { StagedImageChip } from '../components/StagedImageChip'
import { isClaudeAgent, suggestedCommand } from '../components/quickCommands'
import { useComposerDraft } from '../components/useComposerDraft'
import { DROP_ZONE_ATTR, pastedFiles, stageDropped, useFileDrop } from '../components/useFileDrop'
import { readBase64, skippedMessage, useStagedImage } from '../components/useStagedImage'
import { useNarration } from '../hooks/useNarration'
import { useRunChat } from '../hooks/useRunChat'
import { useSpeechEnabled } from '../hooks/useSpeechEnabled'
import { useStickyScroll } from '../hooks/useStickyScroll'
import { buildItems, deriveBubbles, newestTs, normalizeText, provisionalTool, toolRowLabel } from './chatModel'
import type { AssistantItem, Bubble, ChatItem, DividerItem, Optimistic, QuestionItem, ToolCall, ToolsItem, UserItem } from './chatModel'
import { Icon } from '../components/icons'
import { kindIcon, statusIcon } from './chatGlyphs'
import { previewText } from './chatPreview'
import { ownerJumpTarget, ownerMessageTops, type OwnerJump } from './ownerJump'
import { DrivingView } from './DrivingView'
import { loadDriving, saveDriving, answerBlocksTalk } from './driving'
import { nameLabel } from './format'
import { runHash } from './routes'
import { stripVoiceMarker, textDir } from './textDir'
import type { NarrationState } from './narration'
import { ChatMarkdownLazy, ChatPlainText } from './chatMarkdownLazy'
import { preloadChatMarkdown } from './chatMarkdownLoader'
import { LinkifiedText } from './LinkifiedText'
import { MediaStrip } from './ChatMedia'
import { mediaForItem, trailingMedia } from './mediaModel'
import { PermissionBar } from './PermissionBar'
import { useRunMedia } from './useRunMedia'
import { QuestionCard } from './QuestionCard'
import { RunQuestion, RunStatusStrip } from './RunStatusStrip'
import { useVoiceTalk, type VoiceTalkProps } from './useVoiceTalk'
import { useSpeechHighlight } from './useSpeechHighlight'
import { primeVoiceCues } from './voiceCues'

const REVEAL_TICKS = 16
const REVEAL_MS = 1000

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && Boolean(window.matchMedia?.('(prefers-reduced-motion: reduce)').matches)
}

function CollapsibleText({ text }: { text: string }) {
  const [expanded, setExpanded] = useState(false)
  const { preview, truncated } = useMemo(() => previewText(text), [text])
  if (!truncated) return <LinkifiedText text={text} />
  return (
    <>
      <LinkifiedText text={expanded ? text : preview} />
      <button type="button" className="chat-user-toggle" aria-expanded={expanded} onClick={() => setExpanded((v) => !v)}>
        {expanded ? 'Show less' : 'Show more'}
      </button>
    </>
  )
}

function UserBubble({ item }: { item: UserItem }) {
  return (
    <div className="chat-bubble chat-user" dir={textDir(item.text)} data-seq={item.seq} data-id={item.id}>
      <CollapsibleText text={stripVoiceMarker(item.text)} />
    </div>
  )
}

function Divider({ item }: { item: DividerItem }) {
  const [open, setOpen] = useState(false)
  const label = (
    <>
      <span className="chat-glyph"><Icon name="sparkle" /></span>
      {item.text}
    </>
  )
  if (!item.summary) {
    return (
      <div className="chat-divider" data-seq={item.seq} data-id={item.id}>
        {label}
      </div>
    )
  }
  return (
    <>
      <button
        type="button"
        className="chat-divider"
        data-seq={item.seq}
        data-id={item.id}
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
      >
        {label}
        <span className="chat-divider-chevron" aria-hidden="true">{open ? '▾' : '▸'}</span>
      </button>
      {open && (
        <div className="chat-divider-summary">
          <ChatMarkdownLazy text={item.summary} />
        </div>
      )}
    </>
  )
}

interface Speak {
  state: NarrationState
  onPlay: () => void
  onStop: () => void
}

const IDLE_NARRATION: NarrationState = { id: null, phase: 'idle' }

function SpeakRow({ speak }: { speak: Speak }) {
  const { state } = speak
  const active = state.phase === 'loading' || state.phase === 'playing' || state.phase === 'paused'
  return (
    <div className="chat-speak">
      <button
        type="button"
        className={`chat-speak-btn ${state.phase}`}
        aria-label={active ? 'Stop' : 'Play'}
        onClick={active ? speak.onStop : speak.onPlay}
      >
        <span className={state.phase === 'loading' ? 'chat-speak-spinner' : 'chat-speak-glyph'} aria-hidden="true">
          {state.phase === 'loading' ? '' : <Icon name={active ? 'square' : 'play'} size={14} />}
        </span>
      </button>
      {state.phase === 'playing' && state.truncated && <span className="chat-speak-note">narration shortened</span>}
      {state.phase === 'error' && <span className="chat-speak-error" role="alert">{state.error}</span>}
    </div>
  )
}

/** Reveals `item.text` progressively over ~1s when `live`, else complete
 *  immediately. Text folded in mid-reveal continues from what is already
 *  shown and finishes ~1s after the growth. Each id is revealed only once — a
 *  later render of the same id after its reveal is shown complete right away. */
function AssistantBubble({ item, live, reducedMotion, revealed, onRevealed, onTick, speak }: {
  item: AssistantItem
  live: boolean
  reducedMotion: boolean
  revealed: Set<string>
  onRevealed: (id: string) => void
  onTick: () => void
  speak?: Speak
}) {
  const shouldReveal = live && !reducedMotion && !revealed.has(item.id)
  const [display, setDisplay] = useState(shouldReveal ? '' : item.text)
  const [complete, setComplete] = useState(!shouldReveal)
  const shownRef = useRef(0)

  useEffect(() => {
    if (!shouldReveal) {
      setDisplay(item.text)
      setComplete(true)
      return
    }
    const total = item.text.length
    const perTick = Math.max(1, Math.ceil((total - shownRef.current) / REVEAL_TICKS))
    const timer = setInterval(() => {
      shownRef.current = Math.min(total, shownRef.current + perTick)
      onTick()
      if (shownRef.current >= total) {
        setDisplay(item.text)
        setComplete(true)
        onRevealed(item.id)
        clearInterval(timer)
      } else {
        setDisplay(item.text.slice(0, shownRef.current))
      }
    }, REVEAL_MS / REVEAL_TICKS)
    return () => clearInterval(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [item.id, item.text, shouldReveal])

  return (
    <>
      <div className={`chat-bubble chat-assistant${item.commentary ? ' commentary' : ''}`} dir="auto" data-seq={item.seq} data-id={item.id}>
        {complete ? <ChatMarkdownLazy text={display} /> : <ChatPlainText text={display} />}
      </div>
      {speak && <SpeakRow speak={speak} />}
    </>
  )
}

function diffText(diff: { oldText: string; newText: string }): string {
  const oldLines = diff.oldText.split('\n').map((l) => `- ${l}`)
  const newLines = diff.newText.split('\n').map((l) => `+ ${l}`)
  return [...oldLines, ...newLines].join('\n')
}

type ToolDetailState = { status: 'idle' } | { status: 'loading' } | { status: 'error' } | { status: 'ready'; data: ChatToolDetail }

function ToolCallRow({ call, runId }: { call: ToolCall; runId: string }) {
  const [open, setOpen] = useState(false)
  const [detail, setDetail] = useState<ToolDetailState>({ status: 'idle' })
  const status = statusIcon(call.status)

  const handleClick = () => {
    const next = !open
    setOpen(next)
    if (!next || detail.status === 'loading' || detail.status === 'ready') return
    setDetail({ status: 'loading' })
    fetchTool(runId, call.toolCallId).then(
      (data) => setDetail({ status: 'ready', data }),
      () => setDetail({ status: 'error' }),
    )
  }

  return (
    <div className="chat-tool-call">
      <button type="button" className="chat-tool-call-row" aria-expanded={open} onClick={handleClick}>
        <span className="chat-tool-kind" aria-hidden="true"><Icon name={kindIcon(call.kind)} /></span>
        <span className="chat-tool-name">{call.tool}</span>
        {call.title && <span className="chat-tool-title" dir="auto">{call.title}</span>}
        {call.status && (
          <span className="chat-tool-status" data-status={call.status}>
            {status && <span className="chat-glyph"><Icon name={status} /></span>}
            {call.status}
          </span>
        )}
        {call.subagent && (
          <span className="chat-tool-subagent">
            <span className="chat-glyph"><Icon name="fork" /></span>
            subagent
          </span>
        )}
      </button>
      {open && detail.status === 'loading' && <div className="chat-tool-detail">Loading…</div>}
      {open && detail.status === 'error' && <div className="chat-tool-detail error">Couldn't load tool detail</div>}
      {open && detail.status === 'ready' && (
        <div className="chat-tool-detail">
          {detail.data.inputOmitted && (
            <span className="chat-tool-input-omitted">input omitted (over 16 KiB)</span>
          )}
          {detail.data.diff ? (
            <pre className="chat-diff">{diffText(detail.data.diff)}</pre>
          ) : (
            <pre className="chat-tool-output">{detail.data.output}</pre>
          )}
          {detail.data.truncated && <span className="chat-tool-truncated">(truncated)</span>}
        </div>
      )}
    </div>
  )
}

function ToolsRow({ item, runId }: { item: ToolsItem; runId: string }) {
  const [expanded, setExpanded] = useState(false)
  const failed = item.rows.some((r) => r.failed)

  return (
    <div className="chat-tools" data-seq={item.seq} data-id={item.id}>
      <button
        type="button"
        className={`chat-tools-toggle${failed ? ' failed' : ''}`}
        aria-expanded={expanded}
        onClick={() => setExpanded((e) => !e)}
      >
        {item.rows.map((row, i) => (
          <Fragment key={i}>
            {i > 0 && ' · '}
            <span className="chat-glyph"><Icon name={kindIcon(row.kind)} /></span>
            {toolRowLabel(row)}
            {row.failed && <span className="chat-glyph-after"><Icon name="failed" /></span>}
          </Fragment>
        ))}
      </button>
      {expanded && (
        <div className="chat-tools-calls">
          {item.calls.map((call) => (
            <ToolCallRow key={call.toolCallId} call={call} runId={runId} />
          ))}
        </div>
      )}
    </div>
  )
}

function ChatItemRow({ item, runId, canAnswer, answerable, live, reducedMotion, revealed, onRevealed, onTick, onInteractive, speak }: {
  item: ChatItem
  runId: string
  canAnswer: boolean
  answerable: boolean
  live: boolean
  reducedMotion: boolean
  revealed: Set<string>
  onRevealed: (id: string) => void
  onTick: () => void
  onInteractive: (toolCallId: string, interactive: boolean) => void
  speak?: Speak
}) {
  if (item.kind === 'user') return <UserBubble item={item} />
  if (item.kind === 'divider') return <Divider item={item} />
  if (item.kind === 'tools') return <ToolsRow item={item} runId={runId} />
  if (item.kind === 'question') return <QuestionCard item={item} runId={runId} canAnswer={canAnswer} answerable={answerable} onLayout={onTick} onInteractive={onInteractive} />
  return <AssistantBubble item={item} live={live} reducedMotion={reducedMotion} revealed={revealed} onRevealed={onRevealed} onTick={onTick} speak={speak} />
}

const BUBBLE_FLAGS: Partial<Record<Bubble['state'], string>> = {
  pending: 'Sending\u2026',
  queued: "Queued \u2014 sends when the agent's turn ends",
  unconfirmed: 'not confirmed',
  undelivered: 'Not delivered \u2014 the session ended first',
}

const SEND_NOW_CONFIRM_MS = 4000

function OptimisticBubble({ bubble, canResend, canSendNow, onSendNow, onResend, onDismiss }: {
  bubble: Bubble
  canResend: boolean
  canSendNow: boolean
  onSendNow: () => Promise<string | null>
  onResend: () => void
  onDismiss: () => void
}) {
  const { state } = bubble
  const flag = state === 'failed' ? `Not sent: ${bubble.reason ?? 'unknown error'}` : BUBBLE_FLAGS[state]
  const flagged = flag !== undefined
  const dismissable = state === 'failed' || state === 'undelivered' || state === 'unconfirmed'
  const resend = dismissable && canResend
  const label = previewText(stripVoiceMarker(bubble.text)).preview
  const [confirming, setConfirming] = useState(false)
  const [sending, setSending] = useState(false)
  const [sendNowError, setSendNowError] = useState<string | null>(null)
  useEffect(() => {
    if (!confirming) return
    const t = setTimeout(() => setConfirming(false), SEND_NOW_CONFIRM_MS)
    return () => clearTimeout(t)
  }, [confirming])
  // Sending now cuts the agent's current step, so the first tap only asks.
  const sendNowShown = state === 'queued' && canSendNow
  const handleSendNow = async () => {
    if (!confirming) {
      setSendNowError(null)
      setConfirming(true)
      return
    }
    setConfirming(false)
    setSending(true)
    setSendNowError(await onSendNow())
    setSending(false)
  }
  return (
    <div className={`chat-bubble chat-user chat-optimistic ${state}`} dir={textDir(bubble.text)} data-id={bubble.key}>
      <CollapsibleText text={stripVoiceMarker(bubble.text)} />
      {flagged && <span className="chat-optimistic-flag" role="status">{flag}</span>}
      {sendNowShown && sendNowError && <span className="chat-optimistic-flag" role="alert">{`Not sent now: ${sendNowError}`}</span>}
      {sendNowShown && (
        <span className="chat-optimistic-actions">
          <button type="button" className="chat-optimistic-btn" aria-label={`${confirming ? 'Interrupt and send' : 'Send now'}: ${label}`} disabled={sending} onClick={() => void handleSendNow()}>
            {confirming ? 'Interrupt and send' : 'Send now'}
          </button>
        </span>
      )}
      {sendNowShown && confirming && <span className="chat-optimistic-flag" role="status">Cuts the agent's current step</span>}
      {dismissable && (
        <span className="chat-optimistic-actions">
          {resend && <button type="button" className="chat-optimistic-btn" aria-label={`Resend: ${label}`} onClick={onResend}>Resend</button>}
          <button type="button" className="chat-optimistic-btn" aria-label={`Dismiss: ${label}`} onClick={onDismiss}>Dismiss</button>
        </span>
      )}
    </div>
  )
}

/** `onSend` resolves to an error reason, or null once the text was sent.
 *  `questionMode`: the question wizard is the way to answer, so only Esc
 *  shows; the component stays mounted so the draft and staged images survive. */
function Composer({ run, onFocusChange, suggestion, questionMode, onSend, voiceTalk }: {
  run: Run
  onFocusChange: (focused: boolean) => void
  suggestion: string | null
  questionMode: boolean
  onSend: (text: string, opts?: SendOpts) => Promise<string | null>
  voiceTalk: Pick<VoiceTalkProps, 'narration' | 'narrationEnabled' | 'enabled' | 'onHold'>
}) {
  const chatKey = `chat:${run.draft_key ?? run.id}`
  const [text, setText, clearIf, appended] = useComposerDraft(chatKey)
  const { staged, stageFiles, stagePending, stageSettled, currentStaged, staging, remove, clear } = useStagedImage()
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const disabled = !run.caps.terminal
  const working = run.state === 'running' || run.state === 'thinking'
  const address: TerminalAddress = { kind: 'run', id: run.id }
  const voice = useVoiceInput(setText, setError, chatKey, nameLabel(run))
  const talk = useVoiceTalk({ run, questionMode, onSend: (t) => talkSend(t), ...voiceTalk })
  const [typedInTerminal, setTypedInTerminal] = useState('')
  const [clearFirst, setClearFirst] = useState(false)
  const pendingSeq = useRef(0)
  const refreshPending = useCallback(() => {
    if (disabled || questionMode) return
    const seq = ++pendingSeq.current
    void fetchPendingInput({ kind: 'run', id: run.id }).then((t) => {
      if (seq === pendingSeq.current) setTypedInTerminal(t)
    })
  }, [disabled, questionMode, run.id])
  useEffect(() => {
    refreshPending()
    return () => {
      pendingSeq.current++
    }
  }, [refreshPending])
  useEffect(() => {
    if (appended > 0) refreshPending()
    // Only a new append should re-read; refreshPending's identity changes with run and mode.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [appended])
  useLayoutEffect(() => {
    if (textareaRef.current) autoGrow(textareaRef.current)
  }, [text, questionMode])
  const { listening, transcribing, cancel: cancelVoice } = voice
  useEffect(() => {
    if (questionMode && (listening || transcribing)) cancelVoice()
  }, [questionMode, listening, transcribing, cancelVoice])

  // Esc is the user's stop-the-agent key, so it never takes the in-flight
  // gate; only text/image sends do. A failure is shown until the next action
  // starts, and a success never clears another action's error.
  const sendingRef = useRef(false)

  // A spoken message carries the staged images, as a typed send does; one still
  // being prepared holds the send. A failure leaves the images for the retry.
  const talkSend = async (spoken: string) => {
    await stageSettled()
    const files = currentStaged().map((s) => s.file)
    if (files.length === 0) return onSend(spoken)
    if (sendingRef.current) return 'busy — try again'
    sendingRef.current = true
    setSending(true)
    setError(null)
    try {
      let images: { name: string; type: string; data: string }[]
      try {
        images = await Promise.all(files.map(async (file) => ({ name: file.name, type: file.type, data: await readBase64(file) })))
      } catch {
        return 'could not read file'
      }
      const err = await sendImages(address, spoken, images)
      if (!err) {
        clear()
        setClearFirst(false)
        refreshPending()
      }
      return err
    } finally {
      sendingRef.current = false
      setSending(false)
    }
  }

  const prefill = (value: string) => {
    if (text.trim() || staged.length > 0 || stagePending()) return false
    setText(value)
    textareaRef.current?.focus()
    return true
  }

  const attempt = async (send: () => Promise<string | null>, sent: string | null) => {
    const isSend = sent !== null
    if (isSend) {
      if (sendingRef.current) return
      sendingRef.current = true
      setSending(true)
    }
    setError(null)
    let err: string | null
    try {
      err = await send()
    } finally {
      if (isSend) {
        sendingRef.current = false
        setSending(false)
      }
    }
    if (err) {
      setError(err)
      return
    }
    if (isSend) {
      clearIf(sent)
      clear()
      setClearFirst(false)
      refreshPending()
    }
  }

  const handleSend = (closeKeyboard = false) => {
    if (stagePending()) return
    const trimmed = text.trim()
    const opts = clearFirst && typedInTerminal ? { clearFirst: true } : undefined
    if (staged.length > 0) {
      if (closeKeyboard) blurOnTouch(textareaRef.current)
      const files = staged.map((s) => s.file)
      void attempt(async () => {
        let images: { name: string; type: string; data: string }[]
        try {
          images = await Promise.all(files.map(async (file) => ({ name: file.name, type: file.type, data: await readBase64(file) })))
        } catch {
          return 'could not read file'
        }
        return sendImages(address, trimmed, images, opts)
      }, text)
      return
    }
    if (!trimmed) return
    if (closeKeyboard) blurOnTouch(textareaRef.current)
    void attempt(() => onSend(trimmed, opts), text)
  }

  const handleFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files ?? [])
    e.target.value = ''
    if (files.length === 0) return
    if (sendingRef.current) {
      setError('busy — pick the file again')
      return
    }
    try {
      const skipped = await stageFiles(files)
      if (skipped > 0) setError(skippedMessage(skipped))
    } catch {
      setError('could not attach that image')
    }
  }

  const composerRef = useRef<HTMLDivElement>(null)
  const attachFiles = useCallback(async (files: File[]) => {
    if (sendingRef.current) {
      setError('busy — attach the file again')
      return
    }
    try {
      setError(await stageDropped(files, stageFiles))
    } catch {
      setError('could not attach that image')
    }
  }, [stageFiles])
  // A question hides the composer, so a drop has nowhere to land.
  const dropping = useFileDrop(composerRef, !questionMode && !disabled, attachFiles)

  const escButton = (
    <button type="button" className="composer-btn" style={{ minWidth: COMPOSER_TAP_PX, minHeight: COMPOSER_TAP_PX }} disabled={disabled} onClick={() => void attempt(() => sendKey(address, 'Escape'), null)}>
      Esc
    </button>
  )

  if (questionMode) {
    return (
      <div className="chat-composer composer">
        {error && <div className="chat-composer-error" role="alert">{error}</div>}
        <div className="composer-actions">{escButton}</div>
      </div>
    )
  }

  return (
    <div
      className="chat-composer composer"
      ref={composerRef}
      onFocus={() => onFocusChange(true)}
      onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) onFocusChange(false) }}
    >
      {dropping && <DropOverlay />}
      <QuickCommands address={address} agent={disabled ? undefined : run.agent} state={run.state} suggestion={suggestion} onPrefill={prefill}>
        {(commandsToggle) => (
          <>
            {disabled && <div className="chat-composer-reason">No live terminal for this run</div>}
            {error && <div className="chat-composer-error" role="alert">{error}</div>}
            {talk?.panel}
            {!talk && voice.transcribing && <TranscribingPanel />}
            {staged.length > 0 && (
              <div className="staged-chips">
                {staged.map((s) => (
                  <StagedImageChip key={s.id} staged={s} onRemove={() => remove(s.id)} disabled={sending} />
                ))}
              </div>
            )}
            {typedInTerminal && (
              <div className="chat-pending-input">
                <div className="chat-pending-input-label">Already typed in the terminal</div>
                <pre className="chat-pending-input-text" title={typedInTerminal}>{typedInTerminal}</pre>
                <div className="chat-pending-input-choice">
                  <button type="button" aria-pressed={!clearFirst} className="composer-btn" style={{ minHeight: COMPOSER_TAP_PX }} onClick={() => setClearFirst(false)}>
                    Keep (append)
                  </button>
                  <button type="button" aria-pressed={clearFirst} className="composer-btn" style={{ minHeight: COMPOSER_TAP_PX }} onClick={() => setClearFirst(true)}>
                    Clear first
                  </button>
                </div>
              </div>
            )}
            <textarea
              className="composer-field chat-composer-textarea"
              dir="auto"
              name="message"
              autoComplete="off"
              ref={textareaRef}
              value={text}
              disabled={disabled}
              readOnly={voice.transcribing}
              onChange={(e) => setText(e.target.value)}
              onFocus={refreshPending}
              onPaste={(e) => {
                const files = pastedFiles(e)
                if (files.length === 0) return
                e.preventDefault()
                attachFiles(files)
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                  e.preventDefault()
                  handleSend()
                }
              }}
              placeholder="Message…"
              rows={1}
            />
            <div className="composer-actions">
              <input ref={fileInputRef} type="file" multiple accept="image/*" style={{ display: 'none' }} onChange={(e) => void handleFile(e)} />
              <AttachButton disabled={disabled || sending || staging} onClick={() => fileInputRef.current?.click()} />
              {!talk && voice.supported && <VoiceButton listening={voice.listening} busy={voice.transcribing} disabled={disabled} onClick={voice.toggle} />}
              {!disabled && commandsToggle}
              {/* Stop sends the same Escape, so it takes Esc's place while working: the row keeps its button count. */}
              {!working && escButton}
              {talk?.listen}
              <div className="composer-actions-end">
                {working && (
                  <>
                    <span className="composer-working" role="status">
                      <Icon name="dot" size={8} className="icon chat-working-dot" />
                      <span className="composer-working-label">working…</span>
                    </span>
                    <button type="button" className="composer-btn composer-btn--stop" aria-label="Stop agent" style={{ minWidth: COMPOSER_TAP_PX, minHeight: COMPOSER_TAP_PX }} disabled={disabled} onClick={() => void attempt(() => sendKey(address, 'Escape'), null)}>
                      Stop
                    </button>
                  </>
                )}
                {talk?.converse}
                {talk?.talk}
                <SendButton disabled={disabled || sending || staging} onClick={() => handleSend(true)} />
              </div>
            </div>
          </>
        )}
      </QuickCommands>
    </div>
  )
}

export function ChatTab({ run, now, streamConnected = true }: { run: Run; now: number; streamConnected?: boolean }) {
  const { status, epoch, updates, liveIds, more, earlier, loadEarlier, retry } = useRunChat(run.id, true, run.continued_from)
  const items = useMemo(() => buildItems(updates), [updates])
  // A thread that reaches into the earlier session (a boundary marker, or older pages to load)
  // is already one timeline; the link out is only for a chat the server could not stitch.
  const stitched = more || updates.some((u) => u.id.startsWith('session-start:'))
  const { media } = useRunMedia(run)
  // Entries anchored to a row render under it; the rest belong after the last
  // row (a manifest diagram has no anchor to sit in the thread).
  const strips = useMemo(() => {
    const byItem = mediaForItem(items, updates, media)
    const trailing = trailingMedia(items, media, updates)
    // An entry newer than every item is placed on the last item too, so it is
    // dropped there and rendered once, in the trailing strip.
    const inTrailing = new Set(trailing.map((entry) => entry.id))
    for (const [id, entries] of byItem) {
      const kept = entries.filter((entry) => !inTrailing.has(entry.id))
      if (kept.length > 0) byItem.set(id, kept)
      else byItem.delete(id)
    }
    return { byItem, trailing }
  }, [items, updates, media])
  const speech = useSpeechEnabled()
  // `speech` is null until the server answers; only a known `true` narrates.
  const narrationOn = speech === true && !run.id.startsWith('peer-')
  // Talk needs no Gemini key, so the super run keeps it when narration is off.
  const voiceOn = narrationOn || (run.crew?.super === true && !run.id.startsWith('peer-'))
  // Driving mode is the super run's own: a peer's super dispatcher carries `crew.super` verbatim
  // (peer/source.go), so the peer exclusion is what keeps a peer from narrating or showing Talk.
  const superRun = run.crew?.super === true && run.caps.terminal && !run.id.startsWith('peer-')
  const [driving, setDriving] = useState(() => superRun && loadDriving(run.id))
  const drivingOn = superRun && driving
  // Hands-free starts with driving only when the owner tapped into it: the tap is the gesture
  // iOS needs to start audio. A driving view restored on load starts with it off.
  const [handsFree, setHandsFree] = useState(false)
  const [hold, setHold] = useState(false)
  const narration = useNarration({ enabled: narrationOn, runId: run.id, handoff: run.continued_from, epoch, items, liveIds, runState: run.state, hold, forced: drivingOn })
  const { stopFollowing } = useSpeechHighlight(narration.state, narration.position)
  const drivingToggle = useRef<HTMLButtonElement>(null)
  // Only the exit path owes the keyboard its place back; a persisted reopen never had it.
  const restoreFocus = useRef(false)
  const setDrivingMode = (on: boolean) => {
    if (on) {
      // iOS only unlocks play(), the cues and the hands-free meter inside the gesture.
      narration.prime()
      primeVoiceCues()
    } else {
      narration.stop()
      restoreFocus.current = true
    }
    setDriving(on)
    setHandsFree(on)
    saveDriving(run.id, on)
  }
  // Exiting unmounts the overlay and re-mounts the toggle in the same commit, which
  // would otherwise leave focus on <body>.
  useLayoutEffect(() => {
    if (drivingOn || !restoreFocus.current) return
    restoreFocus.current = false
    const toggle = drivingToggle.current
    if (toggle && !toggle.disabled) toggle.focus()
  }, [drivingOn])
  const canAnswer = run.caps.terminal && run.state !== 'done' && run.state !== 'failed'
  const answerable = canAnswer && isClaudeAgent(run.agent)
  const [promptShown, setPromptShown] = useState(false)
  const [composing, setComposing] = useState(false)
  const suggestion = useMemo(() => suggestedCommand(updates), [updates])
  // The driving layout's one big reply: the last assistant block that is not commentary.
  const latest = useMemo(() => {
    for (let i = items.length - 1; i >= 0; i--) {
      const item = items[i]
      if (item.kind === 'assistant' && !item.commentary) return item
    }
    return null
  }, [items])
  const reading = items.find((i): i is AssistantItem => i.kind === 'assistant' && i.id === narration.state.id) ?? null
  const [revealedIds, setRevealedIds] = useState<Set<string>>(new Set())
  const markRevealed = (id: string) => setRevealedIds((prev) => (prev.has(id) ? prev : new Set(prev).add(id)))
  const [revealVersion, setRevealVersion] = useState(0)
  const bumpReveal = useCallback(() => setRevealVersion((v) => v + 1), [])
  const reducedMotion = useMemo(() => prefersReducedMotion(), [])
  useEffect(() => { preloadChatMarkdown() }, [])

  const [pending, setPending] = useState<Optimistic[]>([])
  const [nowTick, setNowTick] = useState(() => Date.now())

  useEffect(() => {
    if (pending.length === 0) return
    const id = setInterval(() => setNowTick(Date.now()), 5000)
    return () => clearInterval(id)
  }, [pending.length])

  const [hiddenQueueIds, setHiddenQueueIds] = useState<ReadonlySet<string>>(new Set())
  const sessionEnded = run.state === 'done' || run.state === 'failed'
  const reconciled = useMemo(
    () => deriveBubbles(pending, updates, { now: nowTick, epoch, sessionEnded, hiddenQueueIds }),
    [pending, updates, nowTick, epoch, sessionEnded, hiddenQueueIds],
  )
  // Drop confirmed bubbles during render (React's "adjusting state" pattern,
  // as in useTerminalLifecycle.ts).
  if (reconciled.confirmed.length > 0) {
    setPending((p) => p.filter((x) => !reconciled.confirmed.includes(x.localId)))
  }

  // "Since" is the newest transcript timestamp seen: provisionalTool compares
  // it with u.ts, and render stays free of Date.now().
  const latestTs = updates.length ? updates[updates.length - 1].ts : 0
  const [toolShown, setToolShown] = useState<{ tool: string; since: number } | null>(
    run.activity.tool ? { tool: run.activity.tool, since: latestTs } : null,
  )
  if (run.activity.tool !== toolShown?.tool) {
    setToolShown(run.activity.tool ? { tool: run.activity.tool, since: latestTs } : null)
  }
  const provisional = toolShown ? provisionalTool(run, updates, toolShown.since) : null

  const working = run.state === 'running' || run.state === 'thinking'
  const { ref: scroller, stuck, onScroll, preserveAnchor, scrollToLatest } = useStickyScroll<HTMLDivElement>(
    [items, provisional, reconciled.bubbles, strips, revealVersion, working],
    items[0]?.seq,
  )

  // Driving unmounts the timeline, so the scroller that comes back is a fresh element:
  // pin it to the latest message instead of wherever the old one was left.
  const wasDriving = useRef(drivingOn)
  useLayoutEffect(() => {
    if (wasDriving.current && !drivingOn) scrollToLatest()
    wasDriving.current = drivingOn
    // scrollToLatest is a fresh closure each render; only the mode flip matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [drivingOn])

  const jumpOwner = useCallback((jump: OwnerJump) => {
    const el = scroller.current
    if (!el) return
    const target = ownerJumpTarget(ownerMessageTops(el), el.scrollTop, jump)
    if (target === null) return
    stopFollowing()
    el.scrollTo({ top: target, behavior: prefersReducedMotion() ? 'auto' : 'smooth' })
  }, [scroller, stopFollowing])

  // Alt+↑/↓ steps between the owner's messages, Alt+Shift+↑ jumps to the latest one.
  useEffect(() => {
    if (drivingOn) return
    const onKey = (e: KeyboardEvent) => {
      if (!e.altKey || e.ctrlKey || e.metaKey) return
      if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return
      // Option+arrows move the caret in a text field.
      const t = e.target
      if (t instanceof HTMLElement && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return
      e.preventDefault()
      jumpOwner(e.key === 'ArrowDown' ? 'next' : e.shiftKey ? 'latest' : 'prev')
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [drivingOn, jumpOwner])

  const handleShowEarlier = () => {
    preserveAnchor()
    void loadEarlier()
  }

  const handleSend = async (text: string, opts?: SendOpts) => {
    const localId = `local-${Date.now()}-${Math.random().toString(36).slice(2)}`
    // The owner's own message is always shown, even when they had scrolled up.
    stopFollowing()
    scrollToLatest()
    setPending((p) => [...p, { localId, text, sentAt: Date.now(), anchorTs: newestTs(updates), epoch: epoch ?? '' }])
    const err = await sendText({ kind: 'run', id: run.id }, text, opts)
    if (err) setPending((p) => p.map((x) => (x.localId === localId ? { ...x, status: 'failed', reason: err } : x)))
    else {
      // A retry from the composer: the same text already failed, and the live bubble supersedes it.
      const key = normalizeText(text)
      setPending((p) => p.filter((x) => !(x.status === 'failed' && normalizeText(x.text) === key)))
    }
    return err
  }

  // Drops a bubble; its queue entry (if any) is hidden so it cannot reappear
  // as a terminal-typed one.
  const dropBubble = (b: Bubble) => {
    if (b.localId) setPending((p) => p.filter((x) => x.localId !== b.localId))
    const queueId = b.queueId
    if (queueId) setHiddenQueueIds((prev) => new Set(prev).add(queueId))
  }

  const handleResend = (b: Bubble) => {
    dropBubble(b)
    void handleSend(b.text)
  }

  const pendingQuestions = answerable
    ? items.filter((i): i is QuestionItem => i.kind === 'question' && i.call.status !== 'completed' && i.call.status !== 'failed')
    : []
  const questionPending = pendingQuestions.length > 0
  // The wizard reports whether its picker is really on screen, so the banner
  // and composer only switch to "answer below" when that is true.
  const [interactiveIds, setInteractiveIds] = useState<Set<string>>(new Set())
  const setInteractive = useCallback((id: string, on: boolean) => {
    setInteractiveIds((prev) => {
      if (prev.has(id) === on) return prev
      const next = new Set(prev)
      if (on) next.add(id)
      else next.delete(id)
      return next
    })
  }, [])
  const modeQuestion = pendingQuestions.find((i) => interactiveIds.has(i.call.toolCallId))
  const questionMode = !!modeQuestion
  const modeQuestionId = modeQuestion?.id
  // A transcript typed into a live permission dialog can confirm it: the driving mode's
  // Talk closes for any dialog, not just the picker the composer already knows about.
  const talkBlocked = answerBlocksTalk({ state: run.state, questionKind: run.question?.kind, pendingAsk: questionPending })

  // Put the card's top at the top of the timeline so the wizard's step label
  // is visible, again after the wizard's first layout change.
  const align = useRef<{ id: string | undefined; left: number }>({ id: undefined, left: 0 })
  useLayoutEffect(() => {
    if (align.current.id !== modeQuestionId) align.current = { id: modeQuestionId, left: modeQuestionId ? 2 : 0 }
    const el = scroller.current
    if (!el || align.current.left <= 0) return
    const card = Array.from(el.querySelectorAll<HTMLElement>('.chat-question')).find((c) => c.dataset.id === modeQuestionId)
    if (!card) return
    align.current.left--
    stopFollowing()
    el.scrollTop += card.getBoundingClientRect().top - el.getBoundingClientRect().top
    onScroll()
    // onScroll is recreated each render; only a new question or layout bump should re-align.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [modeQuestionId, revealVersion])

  const speakFor = (item: AssistantItem): Speak => ({
    state: narration.state.id === item.id ? narration.state : IDLE_NARRATION,
    onPlay: () => narration.play(item),
    onStop: narration.stop,
  })

  const header = (
    <>
      {/* A showing prompt is what the owner must act on: the strip and the Driving toggle go so the thread keeps room.
          On a phone the toggle shares the strip's row (see `.chat-head` in fleet.css). */}
      {!promptShown && (
        <div className="chat-head">
          <RunStatusStrip run={run} now={now} />
          {superRun && (
            <button
              type="button"
              className="chat-driving-toggle"
              aria-pressed={drivingOn}
              aria-label="Driving"
              ref={drivingToggle}
              // `hold` is set while a press, a recording, a countdown or a send is in flight:
              // the capture itself lives in the dictation store (`components/dictation.ts`),
              // keyed by the chat key, so it survives the layout switch and its transcript
              // falls to the composer draft; the countdown is dropped with the unmount.
              title={hold ? 'Driving mode: finish the recording first' : `Driving mode: ${drivingOn ? 'on' : 'off'}`}
              disabled={hold}
              onClick={() => setDrivingMode(!drivingOn)}
            >
              <span className="chat-driving-label">Driving</span>
              <Icon name="car" size={22} className="icon chat-driving-icon" />
            </button>
          )}
        </div>
      )}
      {!(status === 'ready' && run.question?.kind === 'turn') && (
        <RunQuestion run={run} answeredHere={promptShown || questionPending} answerBelow={questionMode} hideText={promptShown} />
      )}
      <PermissionBar run={run} onPrompt={setPromptShown} />
    </>
  )

  if (status === 'loading') {
    return (
      <div className="chat">
        {header}
        <div className="run-detail-empty">Loading chat…</div>
      </div>
    )
  }
  if (status === 'unavailable' || status === 'error') {
    return (
      <div className="chat">
        {header}
        <div className="run-detail-empty">
          <p>{status === 'unavailable' ? 'Chat unavailable' : "Couldn't load chat"}</p>
          <button type="button" className="run-detail-back-cta" onClick={retry}>Retry</button>
        </div>
      </div>
    )
  }

  return (
    <div className="chat" {...{ [DROP_ZONE_ATTR]: '' }}>
      {/* Driving is a modal overlay: leaving the header mounted would keep the status
          strip, the toggle, the question card and the permission bar in the tab order
          behind it, where a keyboard user could answer a hidden prompt. */}
      {!drivingOn && header}

      {drivingOn ? (
        // `drivingOn` swaps the composer for the overlay, which `talkBlocked` covers from
        // the run's data (the wizard the mode unmounts cannot report itself any more).
        <DrivingView run={run} narration={narration} narrationEnabled={narrationOn} narrationKnown={speech !== null} voiceOn={voiceOn} latest={latest} reading={reading} talkBlocked={talkBlocked} onSend={handleSend} onHold={setHold} onExit={() => setDrivingMode(false)} connected={streamConnected} handsFree={handsFree} queued={reconciled.bubbles.filter((b) => b.state === 'queued').length} />
      ) : (
        <>
          {run.continued_from && !stitched && (
            <a className="chat-continued" href={runHash(run.continued_from, 'chat')}>
              Continued from previous session
            </a>
          )}
          <div className="chat-timeline-wrap">
            <div className="chat-timeline" ref={scroller} onScroll={onScroll}>
              {more && (
                <>
                  <button type="button" className="chat-earlier" disabled={earlier === 'loading'} aria-busy={earlier === 'loading'} onClick={handleShowEarlier}>
                    {earlier === 'loading' ? 'Loading…' : earlier === 'error' ? 'Retry' : 'Show earlier'}
                  </button>
                  {earlier === 'error' && <div className="chat-earlier-error" role="alert">Couldn’t load earlier messages</div>}
                </>
              )}

              {items.map((item) => {
                const strip = strips.byItem.get(item.id)
                return (
                  <Fragment key={item.id}>
                    <ChatItemRow
                      item={item}
                      runId={run.id}
                      canAnswer={canAnswer}
                      answerable={answerable}
                      live={liveIds.has(item.id)}
                      reducedMotion={reducedMotion}
                      revealed={revealedIds}
                      onRevealed={markRevealed}
                      onTick={bumpReveal}
                      onInteractive={setInteractive}
                      speak={narrationOn && item.kind === 'assistant' && !item.commentary ? speakFor(item) : undefined}
                    />
                    {strip && <MediaStrip items={strip} runId={run.id} />}
                  </Fragment>
                )
              })}

              {reconciled.bubbles.map((b) => (
                <OptimisticBubble
                  key={b.key}
                  bubble={b}
                  canResend={canAnswer}
                  canSendNow={answerable}
                  onSendNow={() => sendNow({ kind: 'run', id: run.id })}
                  onResend={() => handleResend(b)}
                  onDismiss={() => dropBubble(b)}
                />
              ))}

              {/* Trailing media: after the last row and the optimistic bubbles,
                  before the working rows, so a just-sent message stays above it. */}
              <MediaStrip items={strips.trailing} runId={run.id} />

              {provisional && (
                <div className="chat-provisional" data-id="provisional">
                  <span className="chat-tool-name">{provisional.tool}</span>
                  {provisional.hint && <span className="chat-hint">{provisional.hint}</span>}
                  <span className="chat-provisional-marker" aria-hidden="true"><Icon name="dots" /></span>
                </div>
              )}
            </div>

            <div className={`chat-jump-bar${stuck || composing ? ' chat-jump-bar--rest' : ''}`}>
              {!stuck && (
                <button type="button" className="chat-latest" onClick={() => { stopFollowing(); scrollToLatest() }}>
                  ↓ Latest
                </button>
              )}
              <div className="chat-owner-jump" role="group" aria-label="Your messages">
                <button type="button" aria-label="Previous message of mine" title="Previous message of mine (Alt+↑)" onClick={() => jumpOwner('prev')}><Icon name="up" size={14} /></button>
                <button type="button" aria-label="My latest message" title="My latest message (Alt+Shift+↑)" onClick={() => jumpOwner('latest')}><Icon name="dot" size={14} /></button>
                <button type="button" aria-label="Next message of mine" title="Next message of mine (Alt+↓)" onClick={() => jumpOwner('next')}><Icon name="down" size={14} /></button>
              </div>
            </div>
          </div>

          <Composer key={run.draft_key ?? run.id} run={run} onFocusChange={setComposing} suggestion={suggestion} questionMode={questionMode} onSend={handleSend} voiceTalk={{ narration, narrationEnabled: narrationOn, enabled: voiceOn, onHold: setHold }} />
        </>
      )}
    </div>
  )
}
