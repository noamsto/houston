import { describe, expect, it } from 'vitest'
import { KIND_ICON, TOOL_KINDS, kindIcon, statusIcon } from './chatGlyphs'

describe('chatGlyphs', () => {
  it('has a distinct icon for every ACP tool kind', () => {
    const icons = TOOL_KINDS.map((k) => KIND_ICON[k])
    expect(new Set(icons).size).toBe(TOOL_KINDS.length)
  })

  it('falls back to the "other" icon for an unknown or missing kind', () => {
    expect(kindIcon('switch_mode')).toBe(KIND_ICON.other)
    expect(kindIcon('constructor')).toBe(KIND_ICON.other)
    expect(kindIcon(undefined)).toBe(KIND_ICON.other)
    expect(kindIcon('execute')).toBe(KIND_ICON.execute)
  })

  it('maps call statuses to icons', () => {
    expect(statusIcon('completed')).toBe('check')
    expect(statusIcon('failed')).toBe('failed')
    expect(statusIcon('pending')).toBe('pending')
    expect(statusIcon('in_progress')).toBe('pending')
    expect(statusIcon('weird')).toBeUndefined()
  })
})
