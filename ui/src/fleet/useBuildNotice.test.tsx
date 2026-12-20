import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useBuildNotice } from './useBuildNotice'
import { UpdateNotice } from './UpdateNotice'

const cue = vi.hoisted(() => vi.fn())
vi.mock('./voiceCues', () => ({ cueUpdated: cue }))

function Probe({ connected }: { connected: boolean }) {
  const { build, dismiss } = useBuildNotice(connected)
  return <UpdateNotice build={build} onDismiss={dismiss} />
}

let revision = 'aaa1111'
let subject: string | undefined = 'first'

beforeEach(() => {
  revision = 'aaa1111'
  subject = 'first'
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: true, status: 200, json: () => Promise.resolve({ revision, subject }) })))
})
afterEach(() => {
  cleanup()
  cue.mockClear()
  localStorage.clear()
  vi.unstubAllGlobals()
})

async function reconnect(view: ReturnType<typeof render>) {
  await act(async () => { view.rerender(<Probe connected={false} />) })
  await act(async () => { view.rerender(<Probe connected={true} />) })
}

describe('useBuildNotice', () => {
  it('announces a changed build once, with its revision', async () => {
    const view = render(<Probe connected={true} />)
    await act(async () => {})
    expect(screen.queryByRole('status')).toBeNull()

    revision = 'bbb2222'
    subject = 'new thing'
    await reconnect(view)
    expect(screen.getByRole('status').textContent).toContain('Houston updated')
    expect(screen.getByRole('status').textContent).toContain('bbb2222')
    expect(screen.getByRole('status').textContent).toContain('new thing')

    fireEvent.click(screen.getByLabelText('Dismiss'))
    await reconnect(view)
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('shows nothing for the same build', async () => {
    const view = render(<Probe connected={true} />)
    await act(async () => {})
    await reconnect(view)
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('shows nothing when either build is dev', async () => {
    revision = 'dev'
    const view = render(<Probe connected={true} />)
    await act(async () => {})
    revision = 'bbb2222'
    await reconnect(view)
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('reloads the page from the Reload button', async () => {
    const reload = vi.fn()
    vi.stubGlobal('location', { ...window.location, reload })
    const view = render(<Probe connected={true} />)
    await act(async () => {})
    revision = 'bbb2222'
    await reconnect(view)
    fireEvent.click(screen.getByText('Reload'))
    expect(reload).toHaveBeenCalled()
  })

  it('cues only in driving mode', async () => {
    localStorage.setItem('houston-chat-driving:r1', 'true')
    const view = render(<Probe connected={true} />)
    await act(async () => {})
    revision = 'bbb2222'
    await reconnect(view)
    expect(cue).toHaveBeenCalledTimes(1)
  })

  it('does not cue outside driving mode', async () => {
    const view = render(<Probe connected={true} />)
    await act(async () => {})
    revision = 'bbb2222'
    await reconnect(view)
    expect(cue).not.toHaveBeenCalled()
  })
})
