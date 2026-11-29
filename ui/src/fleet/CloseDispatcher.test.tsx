import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { CloseDispatcher } from './CloseDispatcher'
import type { Run } from '../api/runs'

function dispatcher(p: Partial<Run> = {}, liveWorkers = 2): Run {
  return {
    id: 'd/1', agent: 'claude', state: 'idle', role: 'dispatcher',
    crew: { name: '1700000000-42', live_workers: liveWorkers },
    activity: {}, tokens: { input: 0, output: 0 },
    caps: { terminal: true, reply: true, kill: true },
    updated_at: 1,
    ...p,
  } as Run
}

function reply(status: number, body: unknown): Response {
  const text = JSON.stringify(body)
  return { ok: status >= 200 && status < 300, status, text: async () => text } as Response
}

const fetchMock = vi.fn<(input: string, init?: RequestInit) => Promise<Response>>()

beforeEach(() => {
  fetchMock.mockResolvedValue(reply(200, { closed: true, crew: '1700000000-42', live_workers: 2 }))
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  cleanup()
  fetchMock.mockReset()
  vi.unstubAllGlobals()
})

const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }))

describe('CloseDispatcher', () => {
  it('the first tap sends nothing and names the live-worker count', () => {
    render(<CloseDispatcher run={dispatcher()} />)
    press('Close dispatcher…')
    expect(fetchMock).not.toHaveBeenCalled()
    expect(screen.getByText(/2 live workers are running and will keep running unwatched/)).toBeTruthy()
  })

  it('says so when no workers are running', () => {
    render(<CloseDispatcher run={dispatcher({}, 0)} />)
    press('Close dispatcher…')
    expect(screen.getByText(/No workers are running\./)).toBeTruthy()
  })

  it('Cancel returns to the closed state without a request', () => {
    render(<CloseDispatcher run={dispatcher()} />)
    press('Close dispatcher…')
    press('Cancel')
    expect(screen.getByRole('button', { name: 'Close dispatcher…' })).toBeTruthy()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('confirming posts to the close route without force and reports success', async () => {
    render(<CloseDispatcher run={dispatcher()} />)
    press('Close dispatcher…')
    press('Confirm close')
    await waitFor(() => expect(screen.getByText(/Dispatcher closed\./)).toBeTruthy())
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/runs/d%2F1/close')
    expect(JSON.parse(String(init?.body))).toEqual({})
  })

  it('a busy dispatcher opens as Force close and sends force', async () => {
    render(<CloseDispatcher run={dispatcher({ state: 'running' })} />)
    press('Close dispatcher…')
    expect(screen.getByText(/in the middle of a turn/)).toBeTruthy()
    press('Force close')
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(JSON.parse(String(fetchMock.mock.calls[0][1]?.body))).toEqual({ force: true })
  })

  it('a 409 busy turns the confirm into Force close', async () => {
    fetchMock.mockResolvedValueOnce(reply(409, { error: 'busy', busy: true }))
    render(<CloseDispatcher run={dispatcher()} />)
    press('Close dispatcher…')
    press('Confirm close')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Force close' })).toBeTruthy())
    press('Force close')
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({ force: true })
  })

  it('a 504 reads as dropped, not closed', async () => {
    fetchMock.mockResolvedValueOnce(reply(504, { error: 'peer did not answer in time' }))
    render(<CloseDispatcher run={dispatcher()} />)
    press('Close dispatcher…')
    press('Confirm close')
    await waitFor(() => expect(screen.getByText(/connection dropped/)).toBeTruthy())
  })

  it('Retry sends the request again', async () => {
    fetchMock.mockResolvedValueOnce(reply(502, { error: 'boom' }))
    render(<CloseDispatcher run={dispatcher()} />)
    press('Close dispatcher…')
    press('Confirm close')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy())
    press('Retry')
    await waitFor(() => expect(screen.getByText(/Dispatcher closed\./)).toBeTruthy())
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('reports whether it is active so the card can hide Restart', () => {
    const onActive = vi.fn()
    render(<CloseDispatcher run={dispatcher()} onActive={onActive} />)
    expect(onActive).toHaveBeenLastCalledWith(false)
    press('Close dispatcher…')
    expect(onActive).toHaveBeenLastCalledWith(true)
  })

  it('shows a failure with Retry', async () => {
    fetchMock.mockResolvedValueOnce(reply(502, { error: 'could not end the dispatcher session' }))
    render(<CloseDispatcher run={dispatcher()} />)
    press('Close dispatcher…')
    press('Confirm close')
    await waitFor(() => expect(screen.getByText('could not end the dispatcher session')).toBeTruthy())
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy()
  })

  it('a dropped connection does not claim the dispatcher closed', async () => {
    fetchMock.mockRejectedValueOnce(new Error('offline'))
    render(<CloseDispatcher run={dispatcher()} />)
    press('Close dispatcher…')
    press('Confirm close')
    await waitFor(() => expect(screen.getByText(/connection dropped/)).toBeTruthy())
    expect(screen.queryByText(/Dispatcher closed\./)).toBeNull()
  })
})
