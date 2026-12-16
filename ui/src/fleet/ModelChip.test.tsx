import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { ModelChip } from './ModelChip'
import type { Run } from '../api/runs'
import { sendModelSetting } from '../api/terminal'

vi.mock('../api/terminal', () => ({ sendModelSetting: vi.fn() }))

function run(p: Partial<Run> = {}): Run {
  return {
    id: 'r1', agent: 'claude', state: 'idle', model: 'claude-opus-5-5', effort: 'medium',
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true, chat: true },
    updated_at: 0,
    ...p,
  } as Run
}

afterEach(() => {
  cleanup()
  vi.mocked(sendModelSetting).mockReset()
})

describe('ModelChip', () => {
  it('renders the short model name and effort', () => {
    render(<ModelChip run={run()} />)
    expect(screen.getByRole('button', { name: /Opus · medium/ })).toBeTruthy()
  })

  it('renders nothing without a model', () => {
    const { container } = render(<ModelChip run={run({ model: undefined })} />)
    expect(container.firstChild).toBeNull()
  })

  it('marks the current choices and sends an effort switch for claude', async () => {
    vi.mocked(sendModelSetting).mockResolvedValue(null)
    render(<ModelChip run={run()} />)
    fireEvent.click(screen.getByRole('button', { name: /Opus · medium/ }))
    expect(screen.getByRole('button', { name: 'medium' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByRole('button', { name: 'Opus' }).getAttribute('aria-pressed')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: 'high' }))
    await waitFor(() => expect(sendModelSetting).toHaveBeenCalledWith({ kind: 'run', id: 'r1' }, { effort: 'high' }))
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Model and effort' })).toBeNull())
  })

  it('sends a model switch', async () => {
    vi.mocked(sendModelSetting).mockResolvedValue(null)
    render(<ModelChip run={run()} />)
    fireEvent.click(screen.getByRole('button', { name: /Opus/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Sonnet' }))
    await waitFor(() => expect(sendModelSetting).toHaveBeenCalledWith({ kind: 'run', id: 'r1' }, { model: 'sonnet' }))
  })

  it('shows the refusal and keeps the sheet open', async () => {
    vi.mocked(sendModelSetting).mockResolvedValue("can't send: run is working")
    render(<ModelChip run={run()} />)
    fireEvent.click(screen.getByRole('button', { name: /Opus/ }))
    fireEvent.click(screen.getByRole('button', { name: 'low' }))
    expect((await screen.findByRole('alert')).textContent).toContain('run is working')
    expect(screen.queryByRole('group', { name: 'Model and effort' })).not.toBeNull()
    const chip = screen.getByRole('button', { name: /Opus · medium/ })
    fireEvent.click(chip)
    fireEvent.click(chip)
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('disables the choices while the run is not idle', () => {
    render(<ModelChip run={run({ state: 'running' })} />)
    fireEvent.click(screen.getByRole('button', { name: /Opus/ }))
    expect((screen.getByRole('button', { name: 'high' }) as HTMLButtonElement).disabled).toBe(true)
    expect((screen.getByRole('button', { name: 'Sonnet' }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByText('Switching needs an idle prompt.')).toBeTruthy()
  })

  it('is read-only for an engine without a verified command', () => {
    render(<ModelChip run={run({ agent: 'pi', model: 'gpt-5', effort: undefined })} />)
    expect(screen.getByText('gpt-5')).toBeTruthy()
    expect(screen.queryByRole('button')).toBeNull()
  })
})
