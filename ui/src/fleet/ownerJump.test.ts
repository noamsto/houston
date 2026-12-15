import { describe, expect, it } from 'vitest'
import { ownerJumpTarget } from './ownerJump'

const tops = [0, 400, 900, 1500]

describe('ownerJumpTarget', () => {
  it('latest goes to the newest owner message', () => {
    expect(ownerJumpTarget(tops, 0, 'latest')).toBe(1500)
  })
  it('prev steps to the owner message above the view', () => {
    expect(ownerJumpTarget(tops, 1500, 'prev')).toBe(900)
    expect(ownerJumpTarget(tops, 900, 'prev')).toBe(400)
  })
  it('next steps to the owner message below the view', () => {
    expect(ownerJumpTarget(tops, 400, 'next')).toBe(900)
  })
  it('treats a message already at the top as the current one', () => {
    expect(ownerJumpTarget(tops, 902, 'prev')).toBe(400)
    expect(ownerJumpTarget(tops, 898, 'next')).toBe(1500)
  })
  it('returns null at either end and when there are no owner messages', () => {
    expect(ownerJumpTarget(tops, 0, 'prev')).toBeNull()
    expect(ownerJumpTarget(tops, 1500, 'next')).toBeNull()
    expect(ownerJumpTarget([], 0, 'latest')).toBeNull()
  })
})
