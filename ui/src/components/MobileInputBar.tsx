import { useCallback, useEffect, useRef, useState } from 'react'
import { sendImages, sendKey, sendText, terminalKey, type TerminalAddress } from '../api/terminal'
import { AttachButton, DropOverlay, RecordingElsewhere, SendButton, TranscribingPanel, VoiceButton } from './ComposerControls'
import { autoGrow, useVoiceInput } from './composerHooks'
import type { ToolCall } from '../fleet/chatModel'
import { QuickCommands } from './QuickCommands'
import { StagedImageChip } from './StagedImageChip'
import { TerminalQuestionPanel } from './TerminalQuestionPanel'
import { useComposerDraft } from './useComposerDraft'
import { pastedFiles, stageDropped, useFileDrop } from './useFileDrop'
import { readBase64, skippedMessage, useStagedImage } from './useStagedImage'

interface Props {
  address: TerminalAddress
  choices?: string[]
  inputText?: string
  agent?: string
  runAgent?: string
  runState?: string
  suggestion?: string | null
  draftKey?: string
  runLabel?: string
  question?: { runId: string; call: ToolCall }
}

type QuickAction = { label: string; action: 'text' | 'special'; value: string; title?: string }

// One scrollable row. Everything but /copy is a keystroke (special route: no
// implicit Enter), so a digit answers a numbered prompt without a stray Enter;
// the composer's Send is what appends Enter.
const quickActions: QuickAction[] = [
  { label: 'Esc', action: 'special', value: 'Escape' },
  { label: '^C', action: 'special', value: 'C-c', title: 'Ctrl+C' },
  { label: '↵', action: 'special', value: 'Enter', title: 'Enter' },
  { label: 'Tab', action: 'special', value: 'Tab' },
  { label: '⇧Tab', action: 'special', value: 'BTab', title: 'Shift+Tab' },
  { label: '↑', action: 'special', value: 'Up', title: 'Up' },
  { label: '↓', action: 'special', value: 'Down', title: 'Down' },
  { label: '1', action: 'special', value: '1' },
  { label: '2', action: 'special', value: '2' },
  { label: '3', action: 'special', value: '3' },
  { label: '4', action: 'special', value: '4' },
  { label: '5', action: 'special', value: '5' },
  { label: 'Y', action: 'special', value: 'y' },
  { label: 'N', action: 'special', value: 'n' },
  { label: 'A-p', action: 'special', value: 'M-p', title: 'Alt+P' },
  { label: '^O', action: 'special', value: 'C-o', title: 'Ctrl+O' },
  { label: '^Z', action: 'special', value: 'C-z', title: 'Ctrl+Z' },
  { label: '/copy', action: 'text', value: '/copy' },
]

const pillStyle: React.CSSProperties = {
  background: 'var(--bg-surface)',
  border: '1px solid var(--border)',
  borderRadius: 12,
  color: 'var(--text-secondary)',
  fontSize: 14,
  fontFamily: 'var(--font-mono)',
  padding: '0 14px',
  minHeight: 44,
  cursor: 'pointer',
  whiteSpace: 'nowrap',
  flexShrink: 0,
}

const errorStyle: React.CSSProperties = {
  color: 'var(--accent-error)',
  fontSize: 13,
  padding: '6px 10px 0',
}

const noteStyle: React.CSSProperties = {
  color: 'var(--text-secondary)',
  fontSize: 13,
  padding: '6px 10px 0',
}

export function MobileInputBar({ address, choices, inputText, agent, runAgent, runState, suggestion, draftKey, runLabel, question }: Props) {
  const composerKey = draftKey !== undefined ? `run:${draftKey}` : terminalKey(address)
  const [text, setText, clearIf] = useComposerDraft(composerKey)
  const { staged, stageFiles, stagePending, staging, remove, clear: clearStaged } = useStagedImage()
  const [sending, setSending] = useState(false)
  const [sendError, setSendError] = useState<string | null>(null)
  const [keyError, setKeyError] = useState<string | null>(null)
  const [confirmInterrupt, setConfirmInterrupt] = useState(false)
  const [interactive, setInteractive] = useState(false)
  const sendingRef = useRef(false)
  const keyErrorTimer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(keyErrorTimer.current), [])
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const handleSend = async () => {
    if (sendingRef.current || stagePending()) return
    const sent = text
    const line = sent.trim()
    sendingRef.current = true
    setSending(true)
    setSendError(null)
    const err = staged.length > 0
      ? await Promise.all(staged.map(async ({ file }) => ({ name: file.name, type: file.type, data: await readBase64(file) }))).then(
          (images) => sendImages(address, line, images),
          () => 'could not read file',
        )
      : line
        ? await sendText(address, line)
        : await sendKey(address, 'Enter')
    sendingRef.current = false
    setSending(false)
    if (err) {
      setSendError(`${err} — tap Send to retry`)
      return
    }
    // Keep anything typed while the request was in flight.
    clearIf(sent)
    clearStaged()
    if (textareaRef.current) textareaRef.current.style.height = 'auto'
  }

  const reportKeyError = useCallback((err: string | null) => {
    if (!err) return
    setKeyError(err)
    clearTimeout(keyErrorTimer.current)
    keyErrorTimer.current = setTimeout(() => setKeyError(null), 3000)
  }, [])

  // Claude's prompts are numbered menus answered by their ordinal key. Other
  // agents' choices aren't (Amp reorders the selected item first and selects by
  // cursor), so an ordinal would be wrong there — they keep label + Enter.
  const handleChoice = async (index: number, label: string) => {
    reportKeyError(
      agent === 'claude-code' ? await sendKey(address, String(index + 1)) : await sendText(address, label),
    )
  }

  const handleQuickAction = useCallback(async (action: 'text' | 'special', value: string) => {
    reportKeyError(action === 'special' ? await sendKey(address, value) : await sendText(address, value))
  }, [address, reportKeyError])

  const prefill = (value: string) => {
    if (text.trim() || staged.length > 0 || stagePending()) return false
    setText(value)
    textareaRef.current?.focus()
    return true
  }

  const onTranscript = useCallback((transcript: string) => {
    setText(transcript)
    setSendError(null)
  }, [setText])
  const voice = useVoiceInput(onTranscript, setSendError, composerKey, runLabel)

  const handleFileAttach = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files ?? [])
    // Reset so the same file can be selected again
    e.target.value = ''
    if (files.length === 0) return
    // The in-flight send's success clears the staged files.
    if (sendingRef.current) {
      setSendError('busy — pick the file again')
      return
    }
    try {
      const skipped = await stageFiles(files)
      if (skipped > 0) setSendError(skippedMessage(skipped))
    } catch {
      setSendError('could not attach that image')
    }
  }

  const composerRef = useRef<HTMLDivElement>(null)
  const attachFiles = useCallback(async (files: File[]) => {
    if (sendingRef.current) {
      setSendError('busy — attach the file again')
      return
    }
    try {
      setSendError(await stageDropped(files, stageFiles))
    } catch {
      setSendError('could not attach that image')
    }
  }, [stageFiles])
  const dropping = useFileDrop(composerRef, true, attachFiles)

  return (
    <div
      className="mobile-input-bar"
      style={{
        borderTop: '1px solid var(--border)',
        background: 'var(--bg-header)',
        flexShrink: 0,
        // Clear the home indicator / notch on edge-to-edge phones.
        paddingBottom: 'env(safe-area-inset-bottom)',
        paddingLeft: 'env(safe-area-inset-left)',
        paddingRight: 'env(safe-area-inset-right)',
      }}
    >
      {/* Agent choice buttons */}
      {question && <TerminalQuestionPanel runId={question.runId} call={question.call} onInteractive={setInteractive} />}
      {!interactive && choices && choices.length > 0 && (
        <div
          data-testid="choices"
          style={{
            display: 'flex',
            gap: 8,
            padding: '8px 8px 0',
            flexWrap: 'wrap',
            animation: 'slide-up 0.18s ease-out',
          }}
        >
          {choices.map((c, i) => (
            <button
              key={`${i}-${c}`}
              onClick={() => void handleChoice(i, c)}
              style={{
                background: 'var(--bg-surface)',
                border: '1px solid var(--accent-attention)',
                borderRadius: 8,
                color: 'var(--accent-attention)',
                fontSize: 14,
                minHeight: 44,
                padding: '0 12px',
                cursor: 'pointer',
              }}
            >
              {agent === 'claude-code' ? `${i + 1}. ${c}` : c}
            </button>
          ))}
        </div>
      )}

      {keyError && (
        <div role="alert" data-testid="key-error" style={errorStyle}>
          Key not sent: {keyError}
        </div>
      )}

      <div data-testid="quick-keys" className="composer-strip" style={{ marginTop: 8 }}>
        {quickActions.map((qa) => (
          <button
            key={qa.label}
            className="pill-btn"
            title={qa.title}
            aria-label={qa.title}
            onClick={() => (qa.value === 'C-c' ? setConfirmInterrupt(true) : void handleQuickAction(qa.action, qa.value))}
            style={pillStyle}
          >
            {qa.label}
          </button>
        ))}
      </div>

      {confirmInterrupt && (
        <div role="group" aria-label="Confirm ^C" style={{ ...errorStyle, color: 'var(--text-secondary)', display: 'flex', alignItems: 'center', gap: 8 }}>
          <span>Send ^C?</span>
          <button
            type="button"
            className="pill-btn"
            style={pillStyle}
            onClick={() => {
              setConfirmInterrupt(false)
              void handleQuickAction('special', 'C-c')
            }}
          >
            Confirm
          </button>
          <button type="button" className="pill-btn" style={pillStyle} onClick={() => setConfirmInterrupt(false)}>
            Cancel
          </button>
        </div>
      )}

      <div className="composer" ref={composerRef}>
        {dropping && <DropOverlay />}
        <QuickCommands address={address} agent={runAgent} state={runState} suggestion={suggestion} onPrefill={prefill}>
          {(commandsToggle) => (
            <>
              {sendError && (
                <div role="alert" data-testid="send-error" style={errorStyle}>
                  Not sent: {sendError}
                </div>
              )}

              {staged.length > 0 && (
                <div className="staged-chips">
                  {staged.map((s) => (
                    <StagedImageChip key={s.id} staged={s} onRemove={() => remove(s.id)} disabled={sending} />
                  ))}
                </div>
              )}

              {voice.transcribing && <TranscribingPanel />}
              {voice.elsewhere && <RecordingElsewhere label={voice.elsewhere.label} onStop={voice.elsewhere.stop} style={noteStyle} />}

              <textarea
                className="composer-field"
                dir="auto"
                ref={textareaRef}
                value={text}
                readOnly={voice.transcribing}
                onChange={(e) => {
                  setText(e.target.value)
                  setSendError(null)
                  autoGrow(e.target)
                }}
                onPaste={(e) => {
                  const files = pastedFiles(e)
                  if (files.length === 0) return
                  e.preventDefault()
                  attachFiles(files)
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                    e.preventDefault()
                    void handleSend()
                  }
                }}
                autoCapitalize="off"
                autoCorrect="off"
                spellCheck={false}
                placeholder={(!interactive && !choices?.length && inputText) || 'Send a message...'}
                rows={1}
              />

              <div className="composer-actions">
                <input ref={fileInputRef} type="file" multiple accept="image/*" onChange={(e) => void handleFileAttach(e)} style={{ display: 'none' }} />
                <AttachButton onClick={() => fileInputRef.current?.click()} disabled={sending || staging} />
                {voice.supported && <VoiceButton listening={voice.listening} busy={voice.transcribing} onClick={voice.toggle} />}
                {commandsToggle}
                <div className="composer-spacer" />
                <SendButton onClick={() => void handleSend()} disabled={sending || staging} />
              </div>
            </>
          )}
        </QuickCommands>
      </div>
    </div>
  )
}
